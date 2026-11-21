package htmlcss

import "testing"

// TestFormStateDefinitions checks the HTML form-state definitions behind
// :valid/:invalid, :disabled/:enabled, :checked, :default,
// :indeterminate, :in-range/:out-of-range and :dir() on a parsed tree.
func TestFormStateDefinitions(t *testing.T) {
	root := ParseHTML(`
<form id=f1>
  <input id=req required>
  <input id=reqv required value=x>
  <input id=ro required readonly>
  <input id=email type=email value="a@b.c">
  <input id=bademail type=email value="nope">
  <input id=url type=url value="https://x.test/">
  <input id=badurl type=url value="x.test">
  <input id=num type=number min=1 max=5 value=3>
  <input id=over type=number min=1 max=5 value=9>
  <input id=step type=number min=0 step=2 value=3>
  <input id=garbage type=number min=1 value="abc">
  <input id=rng type=range min=0 max=10 value=50>
  <input id=r1 type=radio name=g required>
  <input id=r2 type=radio name=g>
  <input id=cb type=checkbox checked>
  <select id=sel required><option id=ph value="">Pick</option><option id=o2>B</option></select>
  <select id=sel2><option id=a>A</option><option id=b selected>B</option></select>
  <button id=sub>go</button><button id=sub2>again</button>
</form>
<form id=f2><input id=ok value=1></form>
<fieldset id=fs disabled>
  <legend><input id=inlegend></legend>
  <input id=infs required>
</fieldset>
<select><optgroup id=og disabled><option id=ogo>x</option></optgroup></select>
<div id=rtl dir=rtl><span id=inrtl>a</span><input id=tel type=tel></div>
<div id=auto dir=auto><b>&#1514;</b></div>
<div id=autoskip dir=auto><b dir=ltr>&#1514;</b>a</div>
<progress id=prog></progress>
`)
	byID := map[string]*Node{}
	walkElements(root, func(n *Node) bool {
		if id, ok := n.Attr("id"); ok {
			byID[id] = n
		}
		return true
	})
	cases := []struct {
		sel  string
		id   string
		want bool
	}{
		{":invalid", "req", true},
		{":valid", "reqv", true},
		{":valid", "ro", false}, // readonly bars it from validation
		{":invalid", "ro", false},
		{":valid", "email", true},
		{":invalid", "bademail", true},
		{":valid", "url", true},
		{":invalid", "badurl", true},
		{":in-range", "num", true},
		{":out-of-range", "over", true},
		{":invalid", "over", true},
		{":invalid", "step", true},
		{":valid", "garbage", true}, // sanitized to "" — no constraint applies
		{":in-range", "rng", true},
		{":invalid", "r1", true},
		{":invalid", "r2", true}, // the group is required
		{":indeterminate", "r2", true},
		{":checked", "cb", true},
		{":default", "cb", true},
		{":checked", "ph", true},  // the first option is selected by default
		{":invalid", "sel", true}, // the placeholder label option is selected
		{":checked", "b", true},
		{":checked", "a", false},
		{":default", "sub", true},
		{":default", "sub2", false},
		{":invalid", "f1", true},
		{":valid", "f2", true},
		{":disabled", "infs", true},
		{":enabled", "inlegend", true}, // the first legend escapes the fieldset
		{":valid", "infs", false},      // disabled controls are not candidates
		{":valid", "fs", true},
		{":disabled", "ogo", true},
		{":dir(rtl)", "inrtl", true},
		{":dir(ltr)", "tel", true},
		{":dir(rtl)", "auto", true},
		{":dir(ltr)", "autoskip", true},
		{":indeterminate", "prog", true},
	}
	for _, c := range cases {
		n := byID[c.id]
		if n == nil {
			t.Fatalf("no #%s", c.id)
		}
		sels := parseSelectorList(c.sel)
		if len(sels) != 1 {
			t.Fatalf("%s did not parse", c.sel)
		}
		if got := sels[0].matchesElement(n, selectorState{}); got != c.want {
			t.Errorf("#%s%s = %v, want %v", c.id, c.sel, got, c.want)
		}
	}
}

// A value change restyles the elements whose form state depends on it:
// the form owner (:invalid), a fieldset ancestor, and the other radios of
// a group.
func TestFormStateLiveInvalidation(t *testing.T) {
	res := RenderDoc(
		`<body><form id="f"><fieldset id="fs"><input id="in" required></fieldset>
		   <input id="r1" type="radio" name="g"><input id="r2" type="radio" name="g"></form></body>`,
		`form:invalid { border: 3px solid red; }
		 fieldset:invalid { border: 5px solid red; }
		 input[type=radio]:indeterminate { border: 2px solid blue; }`,
		Options{},
	)
	border := func(id string) float32 {
		if id == "f" || id == "fs" {
			return res.ByID[id].(*El).Style().BorderSize
		}
		return styleOf(t, res.ByID[id]).BorderSize
	}
	if border("f") != 3 || border("fs") != 5 || border("r2") != 2 {
		t.Fatalf("initial: form %v fieldset %v r2 %v, want 3 5 2", border("f"), border("fs"), border("r2"))
	}
	res.ByID["in"].(*El).SetInputValue("x")
	if border("f") != 0 || border("fs") == 5 { // the fieldset keeps its UA 2px border
		t.Errorf("after a value: form %v fieldset %v, want 0 and not 5", border("f"), border("fs"))
	}
	res.ByID["r1"].(*El).SetChecked(true)
	if border("r2") != 0 {
		t.Errorf("checking r1 left r2 :indeterminate (border %v)", border("r2"))
	}
}
