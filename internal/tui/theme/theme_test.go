package theme

import "testing"

func TestDefaultStylesRender(t *testing.T) {
	a := Default()
	if a.User.Render("hello") == "" {
		t.Fatal("expected User to render non-empty")
	}
	if a.Assistant.Render("hello") == "" {
		t.Fatal("expected Assistant to render non-empty")
	}
	if a.Muted.Render("hello") == "" {
		t.Fatal("expected Muted to render non-empty")
	}
	if a.Accent.Render("hello") == "" {
		t.Fatal("expected Accent to render non-empty")
	}
	if a.Success.Render("hello") == "" {
		t.Fatal("expected Success to render non-empty")
	}
	if a.Warning.Render("hello") == "" {
		t.Fatal("expected Warning to render non-empty")
	}
	if a.Danger.Render("hello") == "" {
		t.Fatal("expected Danger to render non-empty")
	}
	if a.Code.Render("hello") == "" {
		t.Fatal("expected Code to render non-empty")
	}
}
