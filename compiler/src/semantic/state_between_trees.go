package semantic

import (
	"bytes"
	"fmt"
	"strings"

	"elisacore/src/ast"
)

// TreeMove says that a program was analyzed in the folder From and is compiled in the folder To,
// another checkout of the same sources. Both are clean absolute paths.
type TreeMove struct{ From, To string }

func (m TreeMove) moves() bool { return m.From != m.To }

// Text gives a text of the analysis as an analysis in To has it. It refuses a text that names
// either folder in any other way than as the start of a path, since it could not tell what an
// analysis in To would have.
func (m TreeMove) Text(text string) (string, error) {
	if !m.moves() || !strings.Contains(text, m.From) && !strings.Contains(text, m.To) {
		return text, nil
	}
	const mark = "\x00"
	from, to := m.From+"/", m.To+"/"
	if strings.Contains(text, mark) {
		return "", fmt.Errorf("a text of the analysis names the folder in an unknown form")
	}
	// One of the folders may lie in the other, such as a worktree inside the main checkout.
	if strings.HasPrefix(to, from) && strings.Contains(text, to) {
		return "", fmt.Errorf("the analysis already names %s", m.To)
	}
	rest := strings.ReplaceAll(text, from, mark)
	if strings.Contains(rest, m.From) || strings.Contains(rest, to) {
		return "", fmt.Errorf("the analysis names %s or %s apart from its files", m.From, m.To)
	}
	return strings.ReplaceAll(rest, mark, to), nil
}

// file gives the file in To for one in From, and any other as it is.
func (m TreeMove) file(name string) string {
	if !m.moves() || strings.HasPrefix(m.To, m.From+"/") && strings.HasPrefix(name, m.To+"/") {
		return name
	}
	if rest, ok := strings.CutPrefix(name, m.From+"/"); ok {
		return m.To + "/" + rest
	}
	return name
}

// Moved is file for callers that pair the files of two programs.
func (m TreeMove) Moved(name string) string { return m.file(name) }

// accepts checks the source that the state was made from. Its bytes stay as they are, since the
// analysis counts positions in them; only `#line` directives may name a folder.
func (m TreeMove) accepts(source []byte) error {
	for line := range bytes.Lines(source) {
		if bytes.HasPrefix(line, []byte("#line ")) {
			continue
		}
		if bytes.Contains(line, []byte(m.From)) || bytes.Contains(line, []byte(m.To)) {
			return fmt.Errorf("the source names the folder of its tree")
		}
	}
	return nil
}

// Keeps reports whether the analysis judges FILE alike in both folders. What a file may do
// depends on where it lies: in the standard library, in the temporary folder or elsewhere.
func (m TreeMove) Keeps(file string) bool {
	moved := m.file(file)
	return ast.IsRuntimeStdSource(file) == ast.IsRuntimeStdSource(moved) &&
		runtimeCarrierCarrierPathIsInternal(file) == runtimeCarrierCarrierPathIsInternal(moved) &&
		runtimeCarrierPathIsTempFixture(file) == runtimeCarrierPathIsTempFixture(moved)
}

// KeepsOrder reports whether FILE, which lies outside of both folders, sorts alike against the
// files of the tree. The analysis breaks ties by file name.
func (m TreeMove) KeepsOrder(file string) bool {
	return strings.Compare(file, m.From+"/") == strings.Compare(file, m.To+"/")
}

// RestoreMovedAnalysisState restores a state that was made in another folder. Update brings it
// to the source at hand like any edit; until then it answers for no source.
func RestoreMovedAnalysisState(data []byte, move TreeMove) (*RetainedAnalysis, error) {
	r, err := restoreAnalysisState(func() (any, error) {
		return semanticStateRegistry().DecodeRenamed(data, move.Text)
	})
	if err != nil {
		return nil, err
	}
	if err := move.accepts(r.src); err != nil {
		return nil, err
	}
	r.recordedIn = move
	return r, nil
}
