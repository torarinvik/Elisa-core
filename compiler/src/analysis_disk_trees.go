package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/semantic"
)

// A new checkout of a program starts from the analysis of another one. Both requests agree in
// every input once the folder of the tree is left out, and an ordinary update replays the
// sources that differ. The offer below is only a hint: the key of the other tree's state is
// computed again from this request, and the state keeps the key it was stored under.
type analysisDiskTree struct {
	Version int
	Key     string
	Root    string
	Origins []string
}

const analysisDiskTreeMaxBytes = 512 << 10

// analysisDiskTreeRoot is the folder that holds the program's own sources, or the folder of this
// request if they lie below it. The standard library may lie elsewhere. Without absolute paths
// there is none.
func analysisDiskTreeRoot(program *loadedProgram) (string, bool) {
	root := ""
	for _, file := range append([]string{program.filename}, program.sourceFiles...) {
		if !filepath.IsAbs(file) || filepath.Clean(file) != file {
			return "", false
		}
		if file != program.filename && ast.IsRuntimeStdSource(file) {
			continue
		}
		if root == "" {
			root = filepath.Dir(file)
		}
		for root != "/" && !strings.HasPrefix(file, root+"/") {
			root = filepath.Dir(root)
		}
	}
	if cwd, err := os.Getwd(); err == nil && strings.HasPrefix(root, cwd+"/") {
		root = cwd
	}
	return root, root != "" && filepath.Dir(root) != "/"
}

// replaceFolder replaces the folder FROM in a path, a setting or a list of them, and leaves other
// folders whose names begin with its name.
func replaceFolder(text, from, to string) string {
	var out strings.Builder
	for {
		before, after, found := strings.Cut(text, from)
		out.WriteString(before)
		if !found {
			return out.String()
		}
		if after == "" || strings.ContainsRune("/:,;\"", rune(after[0])) {
			out.WriteString(to)
		} else {
			out.WriteString(from)
		}
		text = after
	}
}

// analysisDiskTreePath names the offer for every tree that holds this program.
func analysisDiskTreePath(program *loadedProgram, options semantic.AnalyzeOptions, root string) (string, bool) {
	placed, ok := analysisDiskArtifactPlaced(program, options, false, func(text string) string {
		return replaceFolder(text, root, "\x00")
	})
	return filepath.Join(filepath.Dir(placed.path), placed.key+".tree"), ok
}

func publishAnalysisDiskTree(program *loadedProgram, options semantic.AnalyzeOptions, baseline analysisDiskArtifact) error {
	root, ok := analysisDiskTreeRoot(program)
	if !ok {
		return fmt.Errorf("the sources have no folder of their own")
	}
	path, ok := analysisDiskTreePath(program, options, root)
	if !ok {
		return fmt.Errorf("ineligible analysis")
	}
	origins := slices.Clone(program.sourceFiles)
	slices.Sort(origins)
	data, err := json.Marshal(analysisDiskTree{Version: 1, Key: baseline.key, Root: root, Origins: slices.Compact(origins)})
	if err != nil {
		return err
	}
	if len(data) > analysisDiskTreeMaxBytes {
		return fmt.Errorf("the list of sources exceeds its limit")
	}
	return publishAnalysisDiskHint(path, data)
}

// analysisDiskTreeBaseline finds the state that another tree offers, and the move that brings
// it here.
func analysisDiskTreeBaseline(program *loadedProgram, options semantic.AnalyzeOptions) (analysisDiskArtifact, semantic.TreeMove, bool) {
	none := func() (analysisDiskArtifact, semantic.TreeMove, bool) {
		return analysisDiskArtifact{}, semantic.TreeMove{}, false
	}
	root, ok := analysisDiskTreeRoot(program)
	if !ok {
		return none()
	}
	path, ok := analysisDiskTreePath(program, options, root)
	if !ok {
		return none()
	}
	file, err := os.Open(path)
	if err != nil {
		return none()
	}
	defer file.Close()
	var tree analysisDiskTree
	if json.NewDecoder(io.LimitReader(file, analysisDiskTreeMaxBytes)).Decode(&tree) != nil || tree.Version != 1 ||
		!filepath.IsAbs(tree.Root) || filepath.Clean(tree.Root) != tree.Root || tree.Root == root {
		return none()
	}
	move := semantic.TreeMove{From: tree.Root, To: root}
	for _, origin := range append(slices.Clone(program.sourceFiles), program.filename) {
		if move.Moved(origin) != origin {
			return none() // a file of this program lies in the other tree
		}
	}
	for _, origin := range tree.Origins {
		if !move.Keeps(origin) || move.Moved(origin) == origin && !move.KeepsOrder(origin) {
			return none()
		}
	}
	prior := *program
	prior.sourceFiles = tree.Origins
	candidate, ok := analysisDiskArtifactPlaced(&prior, options, true, func(text string) string {
		return replaceFolder(text, root, tree.Root)
	})
	if !ok || candidate.key != tree.Key {
		return none()
	}
	return candidate, move, true
}
