package goal

import (
	"fmt"

	"github.com/charmbracelet/huh"
)

// confirmForm builds a one-question huh form that asks the
// user to confirm a plan before generation kicks off. The
// question text is rendered in the form header. The form is
// returned ready to run via form.Run(); the bool result
// reports the user's choice.
func confirmForm(title, prompt string) *huh.Form {
	return huh.NewForm(
		huh.NewGroup(
			huh.NewConfirm().
				Title(title).
				Description(prompt).
				Affirmative("Yes, generate").
				Negative("Edit the goal").
				Key("confirm"),
		),
	).WithWidth(60)
}

// formatResultMsgForForm turns the orchestrator's refined
// summary into a multi-line description suitable for the
// confirmation form's body. The first line is the title and
// is shown in bold by huh; the rest is the scope + criteria
// in a muted block.
func formatResultMsgForForm(refinedTitle, scope string, criteria []string) string {
	out := refinedTitle
	if scope != "" {
		out += "\n\nScope: " + scope
	}
	if len(criteria) > 0 {
		out += "\n\nAcceptance criteria:"
		for _, c := range criteria {
			out += "\n  - " + c
		}
	}
	return out
}

// mustRunForm runs the form and returns the bool result,
// logging the error if any. The plan is to call this from
// the model's Init() / Update() flow when refine:ok fires;
// a runtime panic on a form failure is acceptable because
// the surrounding bubbletea program will surface it.
func mustRunForm(form *huh.Form) (bool, error) {
	if err := form.Run(); err != nil {
		return false, fmt.Errorf("huh form: %w", err)
	}
	v, ok := form.Get("confirm").(bool)
	if !ok {
		return false, fmt.Errorf("huh form: confirm key not set")
	}
	return v, nil
}
