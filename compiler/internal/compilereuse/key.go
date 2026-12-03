package compilereuse

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"os"
	"sort"
	"strings"
)

// keyFormat names the layout of the reuse key; changing what the key covers changes it.
const keyFormat = "elisa-compile-reuse key v1"

// keyWriter accumulates the reuse key. Every field is written with its length, so that no
// two different sequences of fields write the same bytes.
type keyWriter struct {
	hash hash.Hash
}

func newKeyWriter() keyWriter {
	return keyWriter{hash: sha256.New()}
}

func (writer keyWriter) field(label string, value string) {
	fmt.Fprintf(writer.hash, "%s %d:%s\n", label, len(value), value)
}

func (writer keyWriter) sum() string {
	return hex.EncodeToString(writer.hash.Sum(nil))
}

// reuseKey is the key of `invocation` run by the compiler at `compilerPath`: it covers every
// input that can change the archive the compiler writes.
func reuseKey(invocation compileInvocation, compilerPath string, identities toolIdentities) (string, error) {
	writer := newKeyWriter()
	writer.field("format", keyFormat)
	compilerIdentity, err := identities.compilerIdentity(compilerPath)
	if err != nil {
		return "", err
	}
	writer.field("compiler", compilerIdentity)
	writer.field("reuse tool", identities.ownIdentity)
	workingDirectory, err := os.Getwd()
	if err != nil {
		return "", err
	}
	writer.field("working directory", workingDirectory)
	for _, variable := range compilerEnvironment() {
		writer.field("environment", variable)
	}
	for _, flag := range invocation.flags {
		if err := writeFlag(writer, invocation, flag); err != nil {
			return "", err
		}
	}
	for _, sourceFile := range invocation.sourceFiles {
		writer.field("source file", invocation.normalizeWorkDirectory(sourceFile))
		if err := writeFileContents(writer, sourceFile); err != nil {
			return "", err
		}
	}
	return writer.sum(), nil
}

// compilerEnvironment is every environment variable that names a Go or cgo setting, sorted.
// It includes the target settings (GOOS, GOARCH, GOAMD64 and the like, GOEXPERIMENT) that
// reach the compiler through its environment.
func compilerEnvironment() []string {
	variables := []string{}
	for _, variable := range os.Environ() {
		if strings.HasPrefix(variable, "GO") || strings.HasPrefix(variable, "CGO_") {
			variables = append(variables, variable)
		}
	}
	sort.Strings(variables)
	return variables
}

func writeFlag(writer keyWriter, invocation compileInvocation, flag keyedArgument) error {
	switch flag.kind {
	case switchFlag, valueFlag:
		writer.field("flag -"+flag.name, flag.value)
	case trimPathFlag:
		writer.field("flag -"+flag.name, invocation.normalizeWorkDirectory(flag.value))
	case outputFlag, buildIDFlag:
		writer.field("flag -"+flag.name, "(set per build)")
	case importConfigFlag:
		writer.field("flag -"+flag.name, "(contents follow)")
		return writeImportConfig(writer, flag.value)
	case embedConfigFlag:
		writer.field("flag -"+flag.name, "(contents follow)")
		return writeEmbedConfig(writer, flag.value)
	case inputFileFlag:
		writer.field("flag -"+flag.name, "(contents follow)")
		return writeFileContents(writer, flag.value)
	default:
		return fmt.Errorf("%w: flag -%s has no key rule", errNotReusable, flag.name)
	}
	return nil
}

func writeFileContents(writer keyWriter, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	contents := sha256.New()
	if _, err := io.Copy(contents, file); err != nil {
		return err
	}
	writer.field("contents", hex.EncodeToString(contents.Sum(nil)))
	return nil
}

// writeImportConfig writes the import configuration with each package file replaced by the
// hash of its export data, which is all the compiler reads from it.
func writeImportConfig(writer keyWriter, path string) error {
	contents, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(contents), "\n") {
		directive, argument, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch {
		case directive == "" || strings.HasPrefix(directive, "#"):
			continue
		case directive == "packagefile":
			importPath, archivePath, found := strings.Cut(argument, "=")
			if !found {
				return fmt.Errorf("%w: import configuration line %q", errNotReusable, line)
			}
			exportData, err := exportDataHash(archivePath)
			if err != nil {
				return err
			}
			writer.field("packagefile "+importPath, hex.EncodeToString(exportData[:]))
		case directive == "importmap" || directive == "modinfo":
			writer.field(directive, argument)
		default:
			return fmt.Errorf("%w: import configuration directive %q", errNotReusable, directive)
		}
	}
	return nil
}

// writeEmbedConfig writes the go:embed configuration and the contents of every file it names.
func writeEmbedConfig(writer keyWriter, path string) error {
	contents, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	writer.field("embed configuration", string(contents))
	var configuration struct {
		Files map[string]string
	}
	if err := json.Unmarshal(contents, &configuration); err != nil {
		return fmt.Errorf("%w: embed configuration: %v", errNotReusable, err)
	}
	names := make([]string, 0, len(configuration.Files))
	for name := range configuration.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		writer.field("embedded file", name)
		if err := writeFileContents(writer, configuration.Files[name]); err != nil {
			return err
		}
	}
	return nil
}
