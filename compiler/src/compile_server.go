package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"elisacore/src/backend"
	"elisacore/src/frontendir"
	"elisacore/src/interpreter"
	"elisacore/src/semantic"
	"elisacore/src/unparse"
)

type compileServerRequest struct {
	Mode     string `json:"mode"`
	Filter   string `json:"filter,omitempty"`
	Filename string `json:"filename,omitempty"`
	Source   string `json:"source,omitempty"`
	IR       string `json:"ir,omitempty"`
	// Incremental opts into bounded server-local semantic and native artifact reuse.
	Incremental bool `json:"incremental,omitempty"`
}

type compileServerResponse struct {
	OK        bool   `json:"ok"`
	Output    string `json:"output,omitempty"`
	IR        string `json:"ir,omitempty"`
	Object    string `json:"object,omitempty"` // base64 native O0 object, mode=obj
	Value     string `json:"value,omitempty"`
	Stderr    string `json:"stderr,omitempty"`
	Error     string `json:"error,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
}

func serveCompileServer(addr string, stdout io.Writer, stderr io.Writer) error {
	if strings.TrimSpace(addr) == "" {
		addr = "127.0.0.1:8080"
	}
	if stderr != nil {
		fmt.Fprintf(stderr, "elisacore compile server listening on http://%s\n", addr)
	}
	return http.ListenAndServe(addr, newCompileServerMux(stdout, stderr))
}

func newCompileServerMux(stdout io.Writer, stderr io.Writer) http.Handler {
	return newCompileServerMuxWithSessions(stdout, stderr, newCompileServerSessionCache(defaultCompileServerSessionCacheEntries))
}

func newCompileServerMuxWithSessions(stdout io.Writer, stderr io.Writer, sessions *compileServerSessionCache) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("/api/v1/compile", func(w http.ResponseWriter, r *http.Request) {
		handleCompileServerAPIWithSessions(w, r, sessions)
	})
	return mux
}

func handleCompileServerAPI(w http.ResponseWriter, r *http.Request) {
	handleCompileServerAPIWithSessions(w, r, nil)
}

func handleCompileServerAPIWithSessions(w http.ResponseWriter, r *http.Request, sessions *compileServerSessionCache) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(compileServerResponse{OK: false, Error: "only POST is supported"})
		return
	}
	var req compileServerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(compileServerResponse{OK: false, Error: err.Error()})
		return
	}
	resp, status := executeCompileServerRequestWithSessions(req, sessions)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}

func executeCompileServerRequest(req compileServerRequest) (compileServerResponse, int) {
	return executeCompileServerRequestWithSessions(req, nil)
}

func executeCompileServerRequestWithSessions(req compileServerRequest, sessions *compileServerSessionCache) (compileServerResponse, int) {
	var stderr bytes.Buffer
	program, err := loadedProgramFromRequest(req)
	if err != nil {
		return compileServerResponse{OK: false, Error: err.Error()}, http.StatusBadRequest
	}
	if sessions != nil && req.Incremental && program.file == nil {
		program.tokenCache = sessions.tokens
	}
	mode := normalizeEmitMode(req.Mode)
	if mode == "" {
		mode = emitAST
	}
	var responseIdentity serverNativeIdentity
	responseCacheable := false
	var artifactIdentity serverNativeIdentity
	publishNative := false
	if mode == emitObject && sessions != nil && sessions.replayResponses {
		responseIdentity, responseCacheable = serverNativeObjectIdentity(req, program, sessions)
		if responseCacheable {
			if cached, status, hit := sessions.native.lookupResponse(responseIdentity); hit {
				return cached, status
			}
		}
	}
	var session *semantic.IncrementalAnalysisSession
	if sessions != nil && req.Incremental && compileServerModeAnalyzes(mode) {
		session = sessions.session(program.filename, mode)
	}
	response := compileServerResponse{OK: true}
	switch mode {
	case emitAST:
		file, ok := parseLoadedProgram(program, &stderr)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend parse failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		emitSemanticWarningsIfNoErrorsWithSession(file, &stderr, session)
		var out bytes.Buffer
		printFile(&out, file)
		response.Output = out.String()
	case emitLowered:
		file, ok := parseLoadedProgram(program, &stderr)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend parse failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		response.Output = unparse.FormatFile(file)
	case emitSemantic:
		_, result, ok := analyzeLoadedProgramWithSession(program, &stderr, semantic.AnalyzeOptions{}, session)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend analysis failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		response.Output = generateSemanticReport(result)
	case emitFacts:
		_, result, ok := analyzeLoadedProgramWithSession(program, &stderr, semantic.AnalyzeOptions{}, session)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend analysis failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		facts, err := generateFactTraceReport(result, req.Filter)
		if err != nil {
			return compileServerResponse{OK: false, Error: err.Error(), ErrorCode: "fact_trace_filter", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		response.Output = facts
	case emitUnsafe:
		file, ok := parseLoadedProgram(program, &stderr)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend parse failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		result := analyzeSemanticWithSession(file, semantic.AnalyzeOptions{EnforceUnsafePermissions: true}, session)
		if errs := result.Errors(); len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintf(&stderr, "%s\n", e)
			}
			return compileServerResponse{OK: false, Error: "frontend analysis failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		response.Output = generateUnsafeReport(result)
	case emitProgress:
		file, ok := parseLoadedProgram(program, &stderr)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend parse failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		result := analyzeSemanticWithSession(file, semantic.AnalyzeOptions{EnforceProgressSafety: true}, session)
		if errs := result.Errors(); len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintf(&stderr, "%s\n", e)
			}
			return compileServerResponse{OK: false, Error: "frontend analysis failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		response.Output = generateProgressReport(result)
	case emitFmt:
		file, ok := parseLoadedProgram(program, &stderr)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend parse failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		// Formatting does not analyse the program; see the emitFmt case in emit_runner.go.
		response.Output = unparse.FormatFile(file)
	case emitDoc:
		file, ok := parseLoadedProgram(program, &stderr)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend parse failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		emitSemanticWarningsIfNoErrorsWithSession(file, &stderr, session)
		response.Output = generateReferenceDoc(program.filename, file)
	case emitIR:
		file, _, ok := analyzeLoadedProgramWithSession(program, &stderr, semantic.AnalyzeOptions{}, session)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend analysis failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		encoded, err := frontendir.Encode(buildFrontendIRBundle(program, file))
		if err != nil {
			return compileServerResponse{OK: false, Error: err.Error(), Stderr: strings.TrimSpace(stderr.String())}, http.StatusInternalServerError
		}
		response.IR = base64.StdEncoding.EncodeToString(encoded)
	case emitLLVM:
		_, result, ok := analyzeLoadedProgramWithSession(program, &stderr, semantic.AnalyzeOptions{}, session)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend analysis failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		output, err := backend.GenerateLLVMIRWithOptAndPackedLoweringProfile(result, backend.OptimizationLevel0, backend.DefaultPackedLoweringProfile())
		if err != nil {
			return compileServerResponse{OK: false, Error: err.Error(), Stderr: strings.TrimSpace(stderr.String())}, http.StatusInternalServerError
		}
		response.Output = output
	case emitObject:
		_, result, ok := analyzeLoadedProgramWithSession(program, &stderr, semantic.AnalyzeOptions{}, session)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend analysis failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		// Analysis may outlive an environment/toolchain change. Re-establish
		// current artifact authority rather than looking up with the early key.
		identity, cacheable := serverNativeObjectIdentity(req, program, sessions)
		artifactIdentity = identity
		responseCacheable = responseCacheable && cacheable && identity.config == responseIdentity.config && identity.source == responseIdentity.source
		if cacheable {
			if object, hit := sessions.native.lookup(identity); hit {
				response.Object = object
				break
			}
		}
		dir, err := os.MkdirTemp("", "elisac-server-object-")
		if err != nil {
			return compileServerResponse{OK: false, Error: err.Error()}, http.StatusInternalServerError
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "output.o")
		options := backend.LLVMObjectEmitOptions{OptLevel: backend.OptimizationLevel0, Serial: strings.TrimSpace(req.Filename) == ""}
		// Partition emission externalizes private definitions as hidden symbols and
		// namespaces them by the source filename. The request loader substitutes
		// "request.elisa" when Filename is omitted, which is not a unique unit
		// identity across independently compiled server requests. Keep those
		// requests on direct serial emission so returned objects remain safe to
		// link together.
		if sessions != nil && req.Incremental && strings.TrimSpace(req.Filename) != "" {
			err = sessions.objects.WriteObject(result, path, options)
		} else {
			err = backend.WriteLLVMObjectFileWithOptions(result, path, options)
		}
		if err != nil {
			return compileServerResponse{OK: false, Error: err.Error(), Stderr: strings.TrimSpace(stderr.String())}, http.StatusInternalServerError
		}
		object, err := os.ReadFile(path)
		if err != nil {
			return compileServerResponse{OK: false, Error: err.Error()}, http.StatusInternalServerError
		}
		response.Object = base64.StdEncoding.EncodeToString(object)
		publishNative = cacheable
	case emitInterpret:
		_, result, ok := analyzeLoadedProgramWithSession(program, &stderr, semantic.AnalyzeOptions{}, session)
		if !ok {
			return compileServerResponse{OK: false, Error: "frontend analysis failed", Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		execResult, err := interpreter.Execute(result, interpreter.Options{})
		if err != nil {
			return compileServerResponse{OK: false, Error: err.Error(), Stderr: strings.TrimSpace(stderr.String())}, http.StatusBadRequest
		}
		response.Output = execResult.Stdout
		if !execResult.Return.IsVoid() {
			response.Value = execResult.Return.String()
		}
	default:
		return compileServerResponse{OK: false, Error: fmt.Sprintf("unsupported mode %q", req.Mode)}, http.StatusBadRequest
	}
	if trimmed := strings.TrimSpace(stderr.String()); trimmed != "" {
		response.Stderr = trimmed
	}
	if responseCacheable || publishNative {
		// Never publish an artifact or response under a context that changed
		// during this build. Both tiers share one final context validation.
		current, ok := serverNativeObjectIdentity(req, program, sessions)
		if ok && current.config == artifactIdentity.config && current.source == artifactIdentity.source {
			if publishNative {
				sessions.native.retain(artifactIdentity, response.Object)
			}
			if responseCacheable {
				sessions.native.retainResponse(artifactIdentity, response, http.StatusOK)
			}
		}
	}
	return response, http.StatusOK
}

func loadedProgramFromRequest(req compileServerRequest) (*loadedProgram, error) {
	if strings.TrimSpace(req.Source) == "" && strings.TrimSpace(req.IR) == "" {
		return nil, fmt.Errorf("request must include source or ir")
	}
	if strings.TrimSpace(req.Source) != "" && strings.TrimSpace(req.IR) != "" {
		return nil, fmt.Errorf("request must include source or ir, not both")
	}
	filename := strings.TrimSpace(req.Filename)
	if strings.TrimSpace(req.IR) != "" {
		data, err := base64.StdEncoding.DecodeString(req.IR)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 ir payload: %w", err)
		}
		bundle, err := frontendir.Decode(data)
		if err != nil {
			return nil, err
		}
		if filename == "" {
			filename = bundle.SourceFilename
		}
		if filename == "" {
			filename = "request" + frontendIRExtension
		}
		return &loadedProgram{filename: filename, source: append([]byte(nil), bundle.ResolvedSource...), file: bundle.File}, nil
	}
	if filename == "" {
		filename = "request.elisa"
	}
	return &loadedProgram{filename: filename, source: []byte(req.Source)}, nil
}
