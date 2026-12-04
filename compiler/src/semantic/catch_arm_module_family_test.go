package semantic

import "testing"

// An arm that spells a family without its module prefix names the family of the
// nearest enclosing module that declares it; a family no enclosing module has stays
// unmatched.
func TestMatchCatchArmTagQualifiesByEnclosingModule(t *testing.T) {
	set := &ErrorSetType{Tags: []string{"Outer.Svc.SvcError.Stopped", "Outer.Other.Stopped"}}
	for _, tc := range []struct {
		arm, namespace, want string
		ok                   bool
	}{
		{"SvcError.Stopped", "Outer.Svc", "Outer.Svc.SvcError.Stopped", true},
		{"Svc.SvcError.Stopped", "Outer", "Outer.Svc.SvcError.Stopped", true},
		{"SvcError.Stopped", "Elsewhere", "", false},
		{"SvcError.Stopped", "", "", false},
	} {
		got, ok := MatchCatchArmTag(set, tc.arm, tc.namespace)
		if ok != tc.ok || got != tc.want {
			t.Errorf("arm %q in %q resolved to %q, %v; want %q, %v", tc.arm, tc.namespace, got, ok, tc.want, tc.ok)
		}
	}
}

func TestAnalyzeCatchArmNamesModuleFamilyWithoutPrefix(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "catch_arm_module_family.elisa", `
module Svc:
    public:
        error SvcError:
            Stopped
            Unavailable

        def require(live: bool, audio: bool) -> void error[SvcError]:
            raise SvcError.Stopped if not live
            raise SvcError.Unavailable if not audio

        def status(live: bool, audio: bool) -> i32:
            code: i32 = catch require(live, audio):
                value: 0
                SvcError.Stopped: 1
                SvcError.Unavailable: 2
            code
`)
}
