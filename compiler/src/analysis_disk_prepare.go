package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"elisacore/src/ast"
	"elisacore/src/semantic"
)

// This future belongs to one invocation. Its owner always joins it, including
// parse failures. Nothing survives to answer another compiler request.
type analysisDiskRestoration struct {
	checkpointCandidate bool
	artifact            analysisDiskArtifact
	started             time.Time
	done                chan struct{}
	state               *semantic.RetainedAnalysis
	build               *analysisDiskBuildCheckpoint
	// shadowed is an exact checkpoint kept aside because a completed baseline was preferred.
	// It resumes the build if that baseline's update falls back (see advanceAnalysisDiskBuild).
	shadowed     *analysisDiskBuildCheckpoint
	buildTried   bool
	buildErr     error
	preparation  analysisScratchPreparation
	coldPristine *ast.File
	err          error
	loaded       bool
	familyReplay bool
	movedFrom    string // the folder of the tree whose state this is, when it is not this one
	bytes        int
}

func startAnalysisDiskRestoration(program *loadedProgram, options semantic.AnalyzeOptions) *analysisDiskRestoration {
	artifact, eligible := analysisDiskArtifactFor(program, options)
	if !eligible {
		return nil
	}
	// Established before either parser starts. Sharing tokens does not share AST
	// identity or semantic mutations, and does not retain a server/session cache.
	if program.tokenCache == nil {
		program.tokenCache = newRequestSourceTokenCache()
	}
	pending := &analysisDiskRestoration{artifact: artifact, started: time.Now(), done: make(chan struct{})}
	var buildArtifact analysisDiskArtifact
	if analysisDiskBootstrapEnabled() {
		buildArtifact = analysisBuildArtifact(artifact, program.source)
		if _, statErr := os.Stat(buildArtifact.path); statErr == nil {
			pending.checkpointCandidate = !analysisDiskBaselineSourceMatches(artifact, program.source)
		}
	}
	go func() {
		defer close(pending.done)
		// During a resumable bootstrap, an exact unfinished build is usually
		// more valuable than restoring an older completed baseline and preparing
		// a full scratch graph. A .src byte match is only an ordering hint: the
		// completed snapshot still needs its normal restore and source check.
		if pending.checkpointCandidate {
			pending.buildTried = true
			pending.build, pending.buildErr = restoreAnalysisDiskBuildCheckpoint(buildArtifact, program, options)
			if analysisDiskCheckpointShadows(artifact, pending.build) {
				pending.shadowed = pending.build
				pending.build = nil
			}
			if pending.build != nil {
				return
			}
		}
		load := func(candidate analysisDiskArtifact, restore func([]byte) (*semantic.RetainedAnalysis, error)) error {
			var preparationDone chan analysisScratchPreparation
			err := candidate.withPayload(func(data []byte) error {
				pending.loaded = true
				pending.bytes = len(data)
				// The scheduling guess compares two source texts and reads nothing
				// of the snapshot, so it is made beside the restore, not before it.
				scheduled := make(chan struct{})
				go func() {
					defer close(scheduled)
					if analysisDiskLikelyBodyEdit(artifact, program.source) {
						filename, source, tokens := program.filename, program.source, program.tokenCache
						prepared := semantic.NewLazyParsedRetainedScratch(func() (*ast.File, error) {
							file, ok := parseProgramWithTokenCache(filename, source, io.Discard, tokens)
							if !ok {
								return nil, fmt.Errorf("independent source parse rejected")
							}
							return file, nil
						}, options)
						pending.preparation = analysisScratchPreparation{prepared: prepared}
					} else {
						preparationDone = startAnalysisScratchPreparation(program, options)
					}
				}()
				// RestoreAnalysisState copies any strings and byte slices it retains,
				// so the mapping can be released as soon as this call returns.
				pending.state, pending.err = restore(data)
				<-scheduled
				return nil
			})
			if preparationDone != nil {
				pending.preparation = <-preparationDone
			}
			return err
		}
		err := load(artifact, semantic.RestoreAnalysisState)
		// A family hint never changes the exact artifact's identity or header.
		// Only a missing exact artifact may try a validated added-file baseline.
		if !pending.loaded && os.IsNotExist(err) {
			if candidate, ok := analysisDiskFamilyBaseline(program, options); ok {
				err = load(candidate, semantic.RestoreAnalysisState)
				pending.familyReplay = err == nil && pending.loaded
			}
		}
		if !pending.loaded && os.IsNotExist(err) {
			if candidate, move, ok := analysisDiskTreeBaseline(program, options); ok {
				err = load(candidate, func(data []byte) (*semantic.RetainedAnalysis, error) {
					return semantic.RestoreMovedAnalysisState(data, move)
				})
				if err == nil && pending.loaded {
					pending.movedFrom = move.From
				}
			}
		}
		if err != nil {
			pending.err = err
			if !analysisDiskBootstrapEnabled() && !pending.loaded && os.IsNotExist(err) {
				// No state to replay in one-shot retained analysis. Parse the independent tree alongside
				// the caller's primary parse, borrowing the same tokens.
				pending.coldPristine, _ = parseAnalysisBuildPristine(program)
			}
		}
	}()
	return pending
}

// analysisDiskBaselineSourceMatches is only a restore-ordering hint. The
// source sidecar never admits a semantic state; RestoreAnalysisState,
// MatchesInvocation, and ResultForSource remain the completed-state gates.
func analysisDiskBaselineSourceMatches(artifact analysisDiskArtifact, source []byte) bool {
	matched := false
	err := artifact.withBaselineSource(func(baseline []byte) error {
		matched = bytes.Equal(baseline, source)
		return nil
	})
	return err == nil && matched
}

func (p *analysisDiskRestoration) join() {
	if p != nil {
		<-p.done
	}
}

// release lets go of the restored analysis and of what was prepared to compare it with. The
// request holds this future until its analysis ends, and a full analysis beside gigabytes that
// nothing reads again is much slower: the garbage collector goes through them every time.
func (p *analysisDiskRestoration) release() {
	p.state = nil
	p.preparation = analysisScratchPreparation{}
}

// startOver releases an analysis that cannot be followed to this source. It parses the program
// again for a full one, and beside it the second tree that a full analysis in one go needs.
func (p *analysisDiskRestoration) startOver(program *loadedProgram) (*ast.File, bool) {
	p.release()
	pristine := make(chan *ast.File, 1)
	if p.coldPristine == nil && !analysisDiskBootstrapEnabled() {
		go func() {
			file, _ := parseAnalysisBuildPristine(program)
			pristine <- file
		}()
	} else {
		pristine <- p.coldPristine
	}
	file, ok := parseProgram(program.filename, program.source, io.Discard)
	p.coldPristine = <-pristine
	return file, ok
}

type analysisScratchPreparation struct {
	file     *ast.File
	prepared *semantic.RetainedScratch
	elapsed  time.Duration
}

// Hydration only allocates and reconnects the checked graph; it does not run
// semantic analysis. A separate parse/declaration phase can therefore overlap
// it. Always join preparation before returning, including rejected snapshots,
// so fallback analysis and later requests never inherit background work.
func startAnalysisScratchPreparation(program *loadedProgram, options semantic.AnalyzeOptions) chan analysisScratchPreparation {
	done := make(chan analysisScratchPreparation, 1)
	go func() {
		started := time.Now()
		var preparation analysisScratchPreparation
		if file, ok := parseProgramWithTokenCache(program.filename, program.source, io.Discard, program.tokenCache); ok {
			preparation.file = file
			preparation.prepared = semantic.PrepareRetainedScratch(file, options)
		}
		preparation.elapsed = time.Since(started)
		done <- preparation
	}()
	return done
}

// analysisDiskBaselineSource is the source the stored state was analyzed from.
func (a analysisDiskArtifact) baselineSourcePath() string { return a.path + ".src" }

// analysisDiskLikelyBodyEdit is a bounded scheduling guess, never an admission
// certificate. Trim equal prefix/suffix lines and defer scratch only when the
// remaining changed lines are indented or blank. Semantic Update still checks
// the complete body certificate and materializes independent scratch on decline.
func analysisDiskLikelyBodyEdit(artifact analysisDiskArtifact, source []byte) bool {
	if semantic.RetainedFastPrepareSetting() != "on" {
		return false
	}
	likely := false
	err := artifact.withBaselineSource(func(baseline []byte) error {
		likely = (analysisDiskLikelyBodyEditSources(baseline, source) || analysisDiskLikelyAlignedBodyEdits(baseline, source)) && !analysisDiskEditInsideTypeBlock(baseline, source)
		return nil
	})
	return err == nil && likely
}

// Separate edits to existing body lines need not make the unchanged declarations
// between them look like part of one large edit. This remains a scheduling hint:
// UpdatePrepared independently validates every declaration before reusing state.
func analysisDiskLikelyAlignedBodyEdits(before, after []byte) bool {
	if bytes.Count(before, []byte("\n")) != bytes.Count(after, []byte("\n")) {
		return false
	}
	oldLines := analysisDiskForwardLines{data: before}
	newLines := analysisDiskForwardLines{data: after}
	changed := false
	for {
		oldLine, oldOK := oldLines.next()
		newLine, newOK := newLines.next()
		if !oldOK || !newOK {
			return changed && oldOK == newOK
		}
		if bytes.Equal(oldLine, newLine) {
			continue
		}
		changed = true
		for _, line := range [][]byte{oldLine, newLine} {
			trimmed := bytes.TrimSpace(line)
			if !analysisDiskTriviaLine(trimmed) && (!analysisDiskIndented(line) || analysisDiskContractClause(trimmed)) {
				return false
			}
		}
	}
}

// analysisDiskEditInsideTypeBlock is a scheduling guess: the first changed line sits
// directly in a struct or enum block, so the edit is declaration-level. Starting
// the scratch alongside the restore recovers that overlap.
func analysisDiskEditInsideTypeBlock(before, after []byte) bool {
	limit := min(len(before), len(after))
	at := 0
	for at < limit && before[at] == after[at] {
		at++
	}
	lineStart := bytes.LastIndexByte(after[:at], '\n') + 1
	end := len(after)
	if next := bytes.IndexByte(after[at:], '\n'); next >= 0 {
		end = at + next
	}
	line := after[lineStart:end]
	indent := len(line) - len(bytes.TrimLeft(line, " \t"))
	for cursor := lineStart - 1; cursor > 0 && indent > 0; {
		start := bytes.LastIndexByte(after[:cursor], '\n') + 1
		previous := after[start:cursor]
		cursor = start - 1
		trimmed := bytes.TrimSpace(previous)
		if len(trimmed) == 0 || trimmed[0] == '#' {
			continue
		}
		if len(previous)-len(bytes.TrimLeft(previous, " \t")) < indent {
			return bytes.HasPrefix(trimmed, []byte("struct ")) || bytes.HasPrefix(trimmed, []byte("enum ")) || bytes.HasPrefix(trimmed, []byte("packed "))
		}
	}
	return false
}

// analysisDiskLikelyBodyEditSources preserves bytes.Split's line semantics
// without allocating a slice for every line in either source. It is only a
// scheduling hint; semantic Update still checks the complete body certificate.
func analysisDiskLikelyBodyEditSources(before, after []byte) bool {
	if bytes.Equal(before, after) {
		return true
	}
	beforeCount, afterCount := bytes.Count(before, []byte("\n"))+1, bytes.Count(after, []byte("\n"))+1
	beforeForward := analysisDiskForwardLines{data: before}
	afterForward := analysisDiskForwardLines{data: after}
	prefixLimit := min(beforeCount, afterCount)
	prefix := 0
	for prefix < prefixLimit {
		beforeNext, afterNext := beforeForward, afterForward
		beforeLine, beforeOK := beforeNext.next()
		afterLine, afterOK := afterNext.next()
		if !beforeOK || !afterOK || !bytes.Equal(beforeLine, afterLine) {
			break
		}
		beforeForward, afterForward = beforeNext, afterNext
		prefix++
	}

	beforeReverse := analysisDiskReverseLines{data: before, end: len(before)}
	afterReverse := analysisDiskReverseLines{data: after, end: len(after)}
	suffixLimit := min(beforeCount-prefix, afterCount-prefix)
	suffix := 0
	for suffix < suffixLimit {
		beforeNext, afterNext := beforeReverse, afterReverse
		beforeLine, beforeOK := beforeNext.next()
		afterLine, afterOK := afterNext.next()
		if !beforeOK || !afterOK || !bytes.Equal(beforeLine, afterLine) {
			break
		}
		beforeReverse, afterReverse = beforeNext, afterNext
		suffix++
	}

	for remaining := beforeCount - prefix - suffix; remaining > 0; remaining-- {
		line, ok := beforeForward.next()
		if !ok {
			return false
		}
		trimmed := bytes.TrimSpace(line)
		if !analysisDiskTriviaLine(trimmed) && !bytes.HasPrefix(trimmed, []byte("const ")) && (!analysisDiskIndented(line) || analysisDiskContractClause(trimmed)) {
			return false
		}
	}
	// A lone inserted helper may be admitted without the scratch.
	insertion := beforeCount-prefix-suffix == 0
	helperIndent := -1
	for remaining := afterCount - prefix - suffix; remaining > 0; remaining-- {
		line, ok := afterForward.next()
		if !ok {
			return false
		}
		trimmed := bytes.TrimSpace(line)
		if analysisDiskTriviaLine(trimmed) {
			continue
		}
		indent := len(line) - len(bytes.TrimLeft(line, " \t"))
		if helperIndent >= 0 {
			if indent <= helperIndent || analysisDiskContractClause(trimmed) {
				return false
			}
			continue
		}
		if insertion && (bytes.HasPrefix(trimmed, []byte("def ")) || bytes.HasPrefix(trimmed, []byte("struct "))) {
			helperIndent = indent
			continue
		}
		insertion = false
		if !bytes.HasPrefix(trimmed, []byte("const ")) && (!analysisDiskIndented(line) || analysisDiskContractClause(trimmed)) {
			return false
		}
	}
	return true
}

// A blank line or comment changes no declaration, so even at column zero it is
// worth trying the fast path. Directives such as #include and #line do not qualify.
func analysisDiskTriviaLine(trimmed []byte) bool {
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("#")) || bytes.HasPrefix(trimmed, []byte("# "))
}

type analysisDiskForwardLines struct {
	data   []byte
	offset int
	done   bool
}

func (lines *analysisDiskForwardLines) next() ([]byte, bool) {
	if lines.done {
		return nil, false
	}
	relativeEnd := bytes.IndexByte(lines.data[lines.offset:], '\n')
	if relativeEnd < 0 {
		lines.done = true
		return lines.data[lines.offset:], true
	}
	end := lines.offset + relativeEnd
	line := lines.data[lines.offset:end]
	lines.offset = end + 1
	return line, true
}

type analysisDiskReverseLines struct {
	data []byte
	end  int
	done bool
}

func (lines *analysisDiskReverseLines) next() ([]byte, bool) {
	if lines.done {
		return nil, false
	}
	if lines.end == 0 {
		lines.done = true
		return lines.data[:0], true
	}
	relativeStart := bytes.LastIndexByte(lines.data[:lines.end], '\n')
	if relativeStart < 0 {
		lines.done = true
		return lines.data[:lines.end], true
	}
	line := lines.data[relativeStart+1 : lines.end]
	lines.end = relativeStart
	return line, true
}

// analysisDiskContractClause is a scheduling hint, not an admission check.
// Leading function-body contract statements are lifted into the declaration
// phase, so prepare the independent scratch eagerly when their text changes.
// Protocol methods also permit changes and preserves clauses in their block.
func analysisDiskContractClause(line []byte) bool {
	// Declaration keywords inside a module or impl block are indented too. They
	// need the scratch phase, so start it alongside the restore.
	for _, keyword := range []string{"def ", "struct ", "enum ", "const ", "type ", "global ", "impl ", "module ", "extend "} {
		if bytes.HasPrefix(line, []byte(keyword)) {
			return true
		}
	}
	for _, keyword := range [...]string{"requires", "ensure", "decreases", "uses", "changes", "preserves", "fulfills"} {
		if !bytes.HasPrefix(line, []byte(keyword)) {
			continue
		}
		if len(line) == len(keyword) {
			return true
		}
		next := line[len(keyword)]
		if next == ' ' || next == '\t' || next == '(' || next == '[' || next == ':' || next == '*' {
			return true
		}
	}
	return false
}

func analysisDiskIndented(line []byte) bool {
	return len(line) != 0 && (line[0] == ' ' || line[0] == '\t')
}

// publishBaselineSource records the source a published state was analyzed from.
func (a analysisDiskArtifact) publishBaselineSource(source []byte) error {
	f, err := os.CreateTemp(filepath.Dir(a.path), ".analysis-source-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(source)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), a.baselineSourcePath())
}

// analysisDiskResumeCheckpoint chooses the checkpoint a cold start resumes from. When the
// completed baseline's update fell back, the exact checkpoint it shadowed is the resume point:
// recomputing from zero on every run never accumulates progress.
func analysisDiskResumeCheckpoint(build *analysisDiskBuildCheckpoint, pending *analysisDiskRestoration) *analysisDiskBuildCheckpoint {
	if build != nil || pending == nil {
		return build
	}
	return pending.shadowed
}

// analysisDiskBuildPreferredRemaining is the largest number of unfinished
// declarations for which an exact checkpoint is preferred over a completed
// baseline. A distant checkpoint costs several bounded runs to finish, while
// restoring the baseline and updating it to the current source costs seconds.
var analysisDiskBuildPreferredRemaining = 256

// analysisDiskCheckpointShadows reports whether an exact checkpoint is distant
// from completion while the completed baseline it would shadow exists.
func analysisDiskCheckpointShadows(artifact analysisDiskArtifact, checkpoint *analysisDiskBuildCheckpoint) bool {
	if checkpoint == nil || checkpoint.build == nil {
		return false
	}
	if _, err := os.Stat(artifact.path); err != nil {
		return false
	}
	// A prior update of this exact source fell back. This marker changes only
	// restore ordering; the checkpoint is still fully validated before use.
	if _, err := os.Stat(checkpoint.artifact.path + ".replay-declined"); err == nil {
		return false
	}
	done, total := checkpoint.build.Progress()
	return total-done > analysisDiskBuildPreferredRemaining
}

// rememberAnalysisReplayDecline is best-effort: failure only causes another
// baseline attempt, and the marker never authorizes a cached result.
func rememberAnalysisReplayDecline(checkpoint *analysisDiskBuildCheckpoint) {
	if checkpoint == nil {
		return
	}
	f, err := os.OpenFile(checkpoint.artifact.path+".replay-declined", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		_ = f.Close()
	}
}
