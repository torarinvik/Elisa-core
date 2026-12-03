package compilereuse

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// flagKind says how a compiler flag takes part in the reuse key.
type flagKind int

const (
	// switchFlag takes no separate value; it enters the key as written.
	switchFlag flagKind = iota
	// valueFlag takes a value that enters the key as written.
	valueFlag
	// outputFlag names the archive the compiler writes.
	outputFlag
	// buildIDFlag carries the build ID, which a reused archive receives afresh.
	buildIDFlag
	// workerCountFlag sets the number of back-end workers, which does not change the output.
	workerCountFlag
	// trimPathFlag rewrites recorded paths; its work directory is normalized.
	trimPathFlag
	// importConfigFlag names the import configuration.
	importConfigFlag
	// embedConfigFlag names the go:embed configuration.
	embedConfigFlag
	// inputFileFlag names a file whose contents the compiler reads.
	inputFileFlag
)

// compilerFlags lists the compiler flags whose effect on the output the key covers. A flag
// missing here, such as one that writes a second output or prints to standard output, makes
// the invocation run the real compiler.
var compilerFlags = map[string]flagKind{
	"asan": switchFlag, "B": switchFlag, "C": switchFlag, "clobberdead": switchFlag,
	"clobberdeadreg": switchFlag, "complete": switchFlag, "dwarf": switchFlag,
	"dwarfbasentries": switchFlag, "dwarflocationlists": switchFlag, "dynlink": switchFlag,
	"e": switchFlag, "errorurl": switchFlag, "L": switchFlag, "l": switchFlag,
	"linkshared": switchFlag, "msan": switchFlag, "N": switchFlag, "nolocalimports": switchFlag,
	"pack": switchFlag, "race": switchFlag, "shared": switchFlag, "smallframes": switchFlag,
	"std": switchFlag, "wb": switchFlag,
	"D": valueFlag, "d": valueFlag, "env": valueFlag, "gendwarfinl": valueFlag,
	"goversion": valueFlag, "installsuffix": valueFlag, "lang": valueFlag, "p": valueFlag,
	"spectre":   valueFlag,
	"o":         outputFlag,
	"buildid":   buildIDFlag,
	"c":         workerCountFlag,
	"trimpath":  trimPathFlag,
	"importcfg": importConfigFlag,
	"embedcfg":  embedConfigFlag,
	"symabis":   inputFileFlag, "pgoprofile": inputFileFlag,
}

// keyedArgument is one compiler flag or source file as it enters the reuse key.
type keyedArgument struct {
	kind  flagKind
	name  string
	value string
}

// compileInvocation is a compiler run whose output this command may reuse.
type compileInvocation struct {
	packagePath      string
	outputPath       string
	buildID          string
	importConfigPath string
	// workDirectory is the per-action directory that holds the output; it differs between
	// builds and is normalized in the key.
	workDirectory string
	flags         []keyedArgument
	sourceFiles   []string
}

var errNotReusable = errors.New("invocation is not reusable")

// parseCompileInvocation reads a compiler command line (response files already expanded). It
// returns errNotReusable, wrapped with the reason, for anything the key would not cover.
func parseCompileInvocation(arguments []string) (compileInvocation, error) {
	invocation := compileInvocation{}
	index := 0
	for ; index < len(arguments) && strings.HasPrefix(arguments[index], "-"); index++ {
		name, value, hasValue := strings.Cut(strings.TrimPrefix(arguments[index], "-"), "=")
		kind, known := compilerFlags[name]
		if !known || strings.HasPrefix(name, "-") {
			return invocation, fmt.Errorf("%w: flag %q", errNotReusable, arguments[index])
		}
		if kind != switchFlag && !hasValue {
			index++
			if index == len(arguments) {
				return invocation, fmt.Errorf("%w: flag -%s has no value", errNotReusable, name)
			}
			value = arguments[index]
		}
		switch kind {
		case outputFlag:
			invocation.outputPath = value
		case buildIDFlag:
			invocation.buildID = value
		case importConfigFlag:
			invocation.importConfigPath = value
		case workerCountFlag:
			continue
		}
		if name == "p" {
			invocation.packagePath = value
		}
		if name == "std" {
			return invocation, fmt.Errorf("%w: standard-library package", errNotReusable)
		}
		invocation.flags = append(invocation.flags, keyedArgument{kind: kind, name: name, value: value})
	}
	invocation.sourceFiles = arguments[index:]
	return invocation, invocation.checkComplete()
}

func (invocation *compileInvocation) checkComplete() error {
	switch {
	case invocation.packagePath == "":
		return fmt.Errorf("%w: no -p", errNotReusable)
	case invocation.outputPath == "":
		return fmt.Errorf("%w: no -o", errNotReusable)
	case invocation.buildID == "":
		return fmt.Errorf("%w: no -buildid", errNotReusable)
	case invocation.importConfigPath == "":
		return fmt.Errorf("%w: no -importcfg", errNotReusable)
	case len(invocation.sourceFiles) == 0:
		return fmt.Errorf("%w: no source files", errNotReusable)
	}
	for _, sourceFile := range invocation.sourceFiles {
		if !strings.HasSuffix(sourceFile, ".go") || strings.HasPrefix(sourceFile, "-") {
			return fmt.Errorf("%w: argument %q is not a Go source file", errNotReusable, sourceFile)
		}
	}
	invocation.workDirectory = filepath.Dir(invocation.outputPath)
	return nil
}

// normalizeWorkDirectory replaces this action's work directory in `text`, so that the same
// compile in another build, with another work directory, has the same key.
func (invocation compileInvocation) normalizeWorkDirectory(text string) string {
	return strings.ReplaceAll(text, invocation.workDirectory, "$WORK")
}

// expandResponseFiles replaces each @file argument by the arguments listed in that file, as
// the compiler does. The Go command passes long command lines this way.
func expandResponseFiles(arguments []string) ([]string, error) {
	expanded := make([]string, 0, len(arguments))
	for _, argument := range arguments {
		if !strings.HasPrefix(argument, "@") {
			expanded = append(expanded, argument)
			continue
		}
		contents, err := os.ReadFile(argument[1:])
		if err != nil {
			return nil, err
		}
		nested, err := expandResponseFiles(parseResponseFile(contents))
		if err != nil {
			return nil, err
		}
		expanded = append(expanded, nested...)
	}
	return expanded, nil
}

// parseResponseFile splits a response file the way the compiler's objabi.ParseArgs does:
// whitespace separates arguments, single quotes keep their contents literally, and double
// quotes honour the escapes \\, \", \$, \` and backslash-newline.
func parseResponseFile(contents []byte) []string {
	var arguments []string
	var current strings.Builder
	started, inSingleQuote, inDoubleQuote := false, false, false
	for index := 0; index < len(contents); index++ {
		character := contents[index]
		next := byte(0)
		if index+1 < len(contents) {
			next = contents[index+1]
		}
		switch {
		case inSingleQuote:
			if character == '\'' {
				inSingleQuote = false
			} else {
				current.WriteByte(character)
			}
		case inDoubleQuote:
			switch {
			case character == '\\' && strings.IndexByte("\\\"$`", next) >= 0 && next != 0:
				current.WriteByte(next)
				index++
			case character == '\\' && next == '\n':
				index++
			case character == '\\' && next == '\r' && index+2 < len(contents) && contents[index+2] == '\n':
				index += 2
			case character == '"':
				inDoubleQuote = false
			default:
				current.WriteByte(character)
			}
		case character == ' ' || character == '\t' || character == '\n' || character == '\r':
			if current.Len() > 0 || started {
				arguments = append(arguments, current.String())
				current.Reset()
				started = false
			}
		case character == '\'':
			inSingleQuote, started = true, true
		case character == '"':
			inDoubleQuote, started = true, true
		case character == '\\':
			if index+1 == len(contents) {
				continue // a trailing backslash is dropped
			}
			index++
			switch {
			case next == '\n':
			case next == '\r' && index+1 < len(contents) && contents[index+1] == '\n':
				index++
			default:
				current.WriteByte(next)
				started = true
			}
		default:
			current.WriteByte(character)
		}
	}
	if current.Len() > 0 || started {
		arguments = append(arguments, current.String())
	}
	return arguments
}
