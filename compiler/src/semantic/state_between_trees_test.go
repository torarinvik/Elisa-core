package semantic

import "testing"

func TestATextMovesOnlyAsThePathOfAFile(t *testing.T) {
	for _, step := range []struct {
		move       TreeMove
		text, want string
		refused    bool
	}{
		{TreeMove{"/t/a", "/t/longer"}, "/t/a/src/x.elisa", "/t/longer/src/x.elisa", false},
		{TreeMove{"/t/a", "/t/longer"}, "from /t/a/x to /t/a/y", "from /t/longer/x to /t/longer/y", false},
		{TreeMove{"/t/a", "/t/longer"}, "nothing", "nothing", false},
		{TreeMove{"/t/a", "/t/longer"}, "the folder /t/a itself", "", true},
		{TreeMove{"/t/a", "/t/longer"}, "/t/ab/x", "", true},
		{TreeMove{"/t/a", "/t/longer"}, "/t/longer/x", "", true},
		{TreeMove{"/t/a", "/t/a/inner"}, "/t/a/x", "/t/a/inner/x", false},
		{TreeMove{"/t/a", "/t/a/inner"}, "/t/a/inner/x", "", true},
		{TreeMove{"/t/a/inner", "/t/a"}, "/t/a/inner/x", "/t/a/x", false},
		{TreeMove{"/t/a/inner", "/t/a"}, "/t/a/x", "", true},
	} {
		got, err := step.move.Text(step.text)
		if (err != nil) != step.refused || got != step.want {
			t.Errorf("%v of %q gives %q, %v", step.move, step.text, got, err)
		}
	}
	inner := TreeMove{"/t/a", "/t/a/inner"}
	if once := inner.Moved("/t/a/x"); once != "/t/a/inner/x" || inner.Moved(once) != once {
		t.Errorf("a file moves twice: %q, %q", once, inner.Moved(once))
	}
	if err := (TreeMove{"/t/a", "/t/b"}).accepts([]byte("#line 1 /t/a/x\nname: sview = \"/t/a/x\"\n")); err == nil {
		t.Error("a source that names its folder is accepted")
	}
}
