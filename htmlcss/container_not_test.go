package htmlcss

import (
	"testing"

	"github.com/qizhanchan/qui"
)

// `@container not (…)` (Tailwind's @max-[…] variants) has no container
// name: `not` is the query's negation, not a name to look a container up
// by, so the rule applies to the nearest query container.
func TestContainerQueryNotWithoutName(t *testing.T) {
	w := qui.NewTestWindow(qui.Size{W: 800, H: 400})
	rd := RenderDoc(`<style>
.c{container-type:inline-size;width:300px}
@container not (min-width: 600px){ .hide{display:none} }
@container (min-width: 600px){ .show{display:none} }
@container card not (min-width: 600px){ .named{display:none} }
</style><div class=c style="container-name:card"><p id=a class=hide>a</p><p id=b class=show>b</p><p id=n class=named>n</p></div>`,
		"", Options{Window: w, ViewportWidth: 800, DocumentRoot: true})
	w.SetRoot(rd.Root)
	w.LayoutForTest()
	if !rd.ByID["a"].(*El).DisplayNone() {
		t.Error("@container not (min-width: 600px) did not apply to a 300px container")
	}
	if rd.ByID["b"].(*El).DisplayNone() {
		t.Error("@container (min-width: 600px) applied to a 300px container")
	}
	if !rd.ByID["n"].(*El).DisplayNone() {
		t.Error("@container card not (…) did not apply")
	}
	if got := containerQueryName("style(--x: 1)"); got != "" {
		t.Errorf("style() read as a container name: %q", got)
	}
}
