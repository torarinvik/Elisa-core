package compilereuse

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// settings are the environment variables that configure this command.
type settings struct {
	// cacheDirectory holds the reusable archives; without it every tool runs as usual.
	cacheDirectory string
	// verify compiles even when an archive could be reused, and fails when the two differ.
	verify bool
	// logPath receives one line per compile decision when it is set.
	logPath string
}

func settingsFromEnvironment() settings {
	return settings{
		cacheDirectory: os.Getenv("ELISA_COMPILE_REUSE_DIR"),
		verify:         os.Getenv("ELISA_COMPILE_REUSE_VERIFY") == "1",
		logPath:        os.Getenv("ELISA_COMPILE_REUSE_LOG"),
	}
}

// Run runs the tool named by arguments[0] with the remaining arguments, as `go build
// -toolexec` asks, and returns the exit status. A compile whose inputs match an earlier
// compile reuses that compile's archive; every other invocation runs the tool itself.
func Run(arguments []string) int {
	if len(arguments) == 0 {
		fmt.Fprintln(os.Stderr, "usage: compilereuse tool [arguments...]")
		return 2
	}
	toolPath, toolArguments := arguments[0], arguments[1:]
	configuration := settingsFromEnvironment()
	isCompiler := strings.TrimSuffix(filepath.Base(toolPath), ".exe") == "compile"
	isVersionQuery := len(toolArguments) > 0 && strings.HasPrefix(toolArguments[0], "-V")
	if !isCompiler || isVersionQuery || configuration.cacheDirectory == "" {
		return runTool(toolPath, toolArguments)
	}
	return configuration.compile(toolPath, toolArguments)
}

// compile reuses a stored archive for the compile when one matches its key, and otherwise
// runs the compiler and stores what it writes.
func (configuration settings) compile(compilerPath string, compilerArguments []string) int {
	started := time.Now()
	expanded, err := expandResponseFiles(compilerArguments)
	if err != nil {
		configuration.log("compiled", "?", started, err)
		return runTool(compilerPath, compilerArguments)
	}
	invocation, err := parseCompileInvocation(expanded)
	if err != nil {
		configuration.log("compiled", invocation.packagePath, started, err)
		return runTool(compilerPath, compilerArguments)
	}
	identities, err := newToolIdentities(configuration.cacheDirectory)
	if err != nil {
		configuration.log("compiled", invocation.packagePath, started, err)
		return runTool(compilerPath, compilerArguments)
	}
	key, err := reuseKey(invocation, compilerPath, identities)
	if err != nil {
		configuration.log("compiled", invocation.packagePath, started, err)
		return runTool(compilerPath, compilerArguments)
	}
	store := entryStore{directory: configuration.cacheDirectory}
	archive, loadErr := store.load(invocation.packagePath, key, invocation.buildID)
	switch {
	case loadErr == nil && configuration.verify:
		return configuration.verifyReuse(compilerPath, compilerArguments, invocation, archive, started)
	case loadErr == nil:
		if err := os.WriteFile(invocation.outputPath, archive, 0o666); err == nil {
			configuration.log("reused", invocation.packagePath, started, nil)
			return 0
		}
	}
	status := runTool(compilerPath, compilerArguments)
	if status != 0 {
		return status
	}
	saveErr := error(nil)
	if compiled, err := os.ReadFile(invocation.outputPath); err != nil {
		saveErr = err
	} else {
		saveErr = store.save(invocation.packagePath, key, invocation.buildID, compiled)
	}
	configuration.log("compiled", invocation.packagePath, started, errors.Join(ignoreMissingEntry(loadErr), saveErr))
	return 0
}

// verifyReuse compiles the package and fails when the archive it would have reused differs.
func (configuration settings) verifyReuse(
	compilerPath string, compilerArguments []string, invocation compileInvocation, reused []byte, started time.Time,
) int {
	if status := runTool(compilerPath, compilerArguments); status != 0 {
		return status
	}
	compiled, err := os.ReadFile(invocation.outputPath)
	if err != nil || !bytes.Equal(compiled, reused) {
		configuration.log("verify-failed", invocation.packagePath, started, err)
		fmt.Fprintf(os.Stderr, "compilereuse: the reusable archive of %s differs from a fresh compile\n", invocation.packagePath)
		return 1
	}
	configuration.log("verified", invocation.packagePath, started, nil)
	return 0
}

func ignoreMissingEntry(err error) error {
	if err == errNoEntry {
		return nil
	}
	return err
}

func (configuration settings) log(decision string, packagePath string, started time.Time, detail error) {
	if configuration.logPath == "" {
		return
	}
	line := fmt.Sprintf("%s %s %.3fs", decision, packagePath, time.Since(started).Seconds())
	if detail != nil {
		line += " (" + detail.Error() + ")"
	}
	file, err := os.OpenFile(configuration.logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintln(file, line)
}

// runTool runs a tool with this process's standard streams and returns its exit status. A
// tool named without a directory, such as the C compiler Go asks for its version, is looked
// up on PATH.
func runTool(toolPath string, toolArguments []string) int {
	if !strings.ContainsRune(toolPath, filepath.Separator) {
		if found, err := exec.LookPath(toolPath); err == nil {
			toolPath = found
		}
	}
	command := exec.Command(toolPath, toolArguments...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := command.Run()
	var exitError *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exitError) && exitError.ExitCode() > 0:
		return exitError.ExitCode()
	default:
		fmt.Fprintf(os.Stderr, "compilereuse: %s: %v\n", toolPath, err)
		return 1
	}
}
