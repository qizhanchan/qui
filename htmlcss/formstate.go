package htmlcss

import (
	"math"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/bidi"

	"github.com/qizhanchan/qui/widgets"
)

// Form state for the selector matcher (RFC 0006 P5): the HTML definitions
// behind :disabled/:enabled, :checked, :default, :indeterminate,
// :valid/:invalid, :in-range/:out-of-range and :dir(). Everything reads
// the node tree, plus the live element's control for values the user
// or a script changed (an <input>'s current text is not its `value`
// attribute).
//
// Not modeled: the pattern attribute (it would compile page-supplied
// regular expressions), tooLong/tooShort (they apply only after a user
// edit), badInput, and setCustomValidity.

// isDisableableNode reports whether n is an element the HTML spec lets be
// disabled: button, input, select, textarea, optgroup, option, fieldset.
func isDisableableNode(n *Node) bool { return isFormControlNode(n) }

// actuallyDisabled implements HTML "actually disabled" / "disabled":
// a disabled attribute, an <option> in a disabled <optgroup>, or a
// control inside a disabled <fieldset> but outside its first <legend>.
func actuallyDisabled(n *Node) bool {
	if n == nil || n.Type != ElementNode {
		return false
	}
	_, own := n.Attr("disabled")
	switch n.Tag {
	case "optgroup":
		return own
	case "option":
		if own {
			return true
		}
		if p := n.Parent; p != nil && p.Tag == "optgroup" {
			_, off := p.Attr("disabled")
			return off
		}
		return false
	case "button", "input", "select", "textarea", "fieldset":
		if own {
			return true
		}
		child := n
		for p := n.Parent; p != nil; child, p = p, p.Parent {
			if p.Type != ElementNode || p.Tag != "fieldset" {
				continue
			}
			if _, off := p.Attr("disabled"); off && child != firstLegendChild(p) {
				return true
			}
		}
	}
	return false
}

func firstLegendChild(fs *Node) *Node {
	for _, c := range fs.Children {
		if c.Type == ElementNode && c.Tag == "legend" {
			return c
		}
	}
	return nil
}

// inputType is an <input>'s type in canonical form; an unknown type is
// "text".
func inputType(n *Node) string {
	t, _ := n.Attr("type")
	t = strings.ToLower(strings.TrimSpace(t))
	switch t {
	case "hidden", "search", "tel", "url", "email", "password", "date",
		"month", "week", "time", "datetime-local", "number", "range",
		"color", "checkbox", "radio", "file", "submit", "image", "reset",
		"button":
		return t
	}
	return "text"
}

// buttonType is a <button>'s type: submit unless reset or button.
func buttonType(n *Node) string {
	t, _ := n.Attr("type")
	switch t = strings.ToLower(strings.TrimSpace(t)); t {
	case "reset", "button":
		return t
	}
	return "submit"
}

// controlValue is the current value of an input or textarea: the live
// control's text when it has one, else the default value (the value
// attribute, a textarea's text content).
func controlValue(n *Node) string {
	if e := n.live; e != nil {
		if e.isColorInput() {
			return e.ctl().colorValue
		}
		switch e.ctl().backing.(type) {
		case *widgets.Input, *widgets.TextArea, *widgets.Slider:
			return e.InputValue()
		}
	}
	if n.Tag == "textarea" {
		return liveTextContent(n)
	}
	v, _ := n.Attr("value")
	return v
}

// sanitizedValue applies the type's value sanitization algorithm (the
// subset that decides validity): line breaks out of single-line text,
// trimmed URLs and emails, and an unparseable number becomes "".
func sanitizedValue(n *Node, typ string) string {
	v := controlValue(n)
	switch typ {
	case "text", "search", "tel", "password":
		return stripNewlines(v)
	case "url", "email":
		return strings.Trim(stripNewlines(v), " \t\n\f\r")
	case "number", "range":
		if _, ok := parseHTMLFloat(v); !ok {
			return ""
		}
	}
	return v
}

func stripNewlines(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

// parseHTMLFloat is the HTML "valid floating-point number" check plus its
// value: an optional '-', digits with an optional fraction, an optional
// exponent. No leading '+', no leading '.', no whitespace, no Inf/NaN.
func parseHTMLFloat(s string) (float64, bool) {
	if s == "" {
		return 0, false
	}
	i := 0
	if s[0] == '-' {
		i++
	}
	digits := func() int {
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i - start
	}
	if digits() == 0 {
		return 0, false
	}
	if i < len(s) && s[i] == '.' {
		i++
		if digits() == 0 {
			return 0, false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '-' || s[i] == '+') {
			i++
		}
		if digits() == 0 {
			return 0, false
		}
	}
	if i != len(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// isCheckedNode implements :checked — a checkbox or radio's checkedness,
// an option's selectedness.
func isCheckedNode(n *Node) bool {
	switch n.Tag {
	case "input":
		switch inputType(n) {
		case "checkbox", "radio":
			if e := n.live; e != nil {
				return e.checkedNow()
			}
			_, ok := n.Attr("checked")
			return ok
		}
	case "option":
		return optionSelected(n)
	}
	return false
}

// ownerSelect is the <select> an option belongs to (its parent, or the
// parent of its optgroup), nil when none.
func ownerSelect(opt *Node) *Node {
	p := opt.Parent
	if p != nil && p.Tag == "optgroup" {
		p = p.Parent
	}
	if p != nil && p.Type == ElementNode && p.Tag == "select" {
		return p
	}
	return nil
}

// selectRows lists a select's rows the way El.SyncOptions builds them:
// each option, with a nil heading row for a labelled optgroup — so a live
// SelectedIndex addresses the same row.
func selectRows(sel *Node) []*Node {
	var rows []*Node
	var walk func(p *Node)
	walk = func(p *Node) {
		for _, c := range p.Children {
			if c.Type != ElementNode {
				continue
			}
			switch c.Tag {
			case "option":
				rows = append(rows, c)
			case "optgroup":
				if p == sel {
					if strings.TrimSpace(c.AttrOr("label", "")) != "" {
						rows = append(rows, nil)
					}
					walk(c)
				}
			}
		}
	}
	walk(sel)
	return rows
}

func selectMultiple(sel *Node) bool {
	_, ok := sel.Attr("multiple")
	return ok
}

// selectDisplaySize is the select's display size: its size attribute, or
// 4 for a multiple select and 1 otherwise.
func selectDisplaySize(sel *Node) int {
	if v, ok := sel.Attr("size"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			return n
		}
	}
	if selectMultiple(sel) {
		return 4
	}
	return 1
}

// selectedOption is a single select's selected option: the live
// selection when the element has one, else the last option with a
// selected attribute, else (display size 1) the first enabled option.
func selectedOption(sel *Node) *Node {
	rows := selectRows(sel)
	if e := sel.live; e != nil && len(e.ctl().selectItems) == len(rows) {
		if i := e.SelectedIndex(); i >= 0 && i < len(rows) && rows[i] != nil {
			return rows[i]
		}
	}
	var last *Node
	for _, o := range rows {
		if o == nil {
			continue
		}
		if _, ok := o.Attr("selected"); ok {
			last = o
		}
	}
	if last != nil || selectDisplaySize(sel) != 1 {
		return last
	}
	for _, o := range rows {
		if o != nil && !actuallyDisabled(o) {
			return o
		}
	}
	return nil
}

func optionSelected(opt *Node) bool {
	sel := ownerSelect(opt)
	if sel == nil || selectMultiple(sel) {
		_, ok := opt.Attr("selected")
		return ok
	}
	return selectedOption(sel) == opt
}

// isDefaultNode implements :default: a checkbox/radio with the checked
// attribute, an option with the selected attribute, and a form's default
// button (its first submit button in tree order).
func isDefaultNode(n *Node) bool {
	switch n.Tag {
	case "input":
		switch inputType(n) {
		case "checkbox", "radio":
			_, ok := n.Attr("checked")
			return ok
		case "submit", "image":
			return isDefaultButton(n)
		}
	case "option":
		_, ok := n.Attr("selected")
		return ok
	case "button":
		return buttonType(n) == "submit" && isDefaultButton(n)
	}
	return false
}

func isSubmitButton(n *Node) bool {
	switch n.Tag {
	case "button":
		return buttonType(n) == "submit"
	case "input":
		t := inputType(n)
		return t == "submit" || t == "image"
	}
	return false
}

func isDefaultButton(n *Node) bool {
	form := formOwner(n)
	if form == nil {
		return false
	}
	var first *Node
	walkElements(treeRoot(form), func(c *Node) bool {
		if isSubmitButton(c) && formOwner(c) == form {
			first = c
			return false
		}
		return true
	})
	return first == n
}

// isIndeterminateNode implements the attribute-visible part of
// :indeterminate: a radio whose group has no checked member, and a
// <progress> without a value.
func isIndeterminateNode(n *Node) bool {
	switch n.Tag {
	case "input":
		if inputType(n) != "radio" {
			return false
		}
		for _, r := range radioGroup(n) {
			if isCheckedNode(r) {
				return false
			}
		}
		return true
	case "progress":
		_, ok := n.Attr("value")
		return !ok
	}
	return false
}

// formOwner is a form-associated element's form owner: the form its form
// attribute names, else its nearest form ancestor.
func formOwner(n *Node) *Node {
	if id, ok := n.Attr("form"); ok {
		var found *Node
		if id != "" {
			walkElements(treeRoot(n), func(c *Node) bool {
				if v, ok := c.Attr("id"); ok && v == id {
					found = c
					return false
				}
				return true
			})
		}
		if found != nil && found.Tag == "form" {
			return found
		}
		return nil
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == ElementNode && p.Tag == "form" {
			return p
		}
	}
	return nil
}

func treeRoot(n *Node) *Node {
	for n.Parent != nil {
		n = n.Parent
	}
	return n
}

// walkElements visits the element descendants of n (n included) in tree
// order until fn returns false.
func walkElements(n *Node, fn func(*Node) bool) bool {
	if n.Type == ElementNode && !fn(n) {
		return false
	}
	for _, c := range n.Children {
		if !walkElements(c, fn) {
			return false
		}
	}
	return true
}

// radioGroup lists the radios in n's group: same name, same form owner,
// same tree. A radio without a name is a group of one.
func radioGroup(n *Node) []*Node {
	name, _ := n.Attr("name")
	if name == "" {
		return []*Node{n}
	}
	form := formOwner(n)
	scope := form
	if scope == nil {
		scope = treeRoot(n)
	}
	var group []*Node
	walkElements(scope, func(c *Node) bool {
		if c.Tag == "input" && inputType(c) == "radio" && c.AttrOr("name", "") == name && formOwner(c) == form {
			group = append(group, c)
		}
		return true
	})
	return group
}

// validationCandidate reports whether n is a candidate for constraint
// validation: a submittable element (button, input, select, textarea)
// not barred by type, disabled, readonly or a datalist ancestor.
func validationCandidate(n *Node) bool {
	switch n.Tag {
	case "input":
		switch inputType(n) {
		case "hidden", "reset", "button":
			return false
		}
		if _, ro := n.Attr("readonly"); ro && readonlyApplies(inputType(n)) {
			return false
		}
	case "textarea":
		if _, ro := n.Attr("readonly"); ro {
			return false
		}
	case "button":
		if buttonType(n) != "submit" {
			return false
		}
	case "select":
	default:
		return false
	}
	if actuallyDisabled(n) {
		return false
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Tag == "datalist" {
			return false
		}
	}
	return true
}

func readonlyApplies(typ string) bool {
	switch typ {
	case "text", "search", "url", "tel", "email", "password", "date",
		"month", "week", "time", "datetime-local", "number":
		return true
	}
	return false
}

// satisfiesConstraints reports whether a validation candidate has no
// validity error the engine models: valueMissing, typeMismatch,
// rangeUnderflow / rangeOverflow and stepMismatch.
func satisfiesConstraints(n *Node) bool {
	switch n.Tag {
	case "textarea":
		_, req := n.Attr("required")
		return !req || controlValue(n) != ""
	case "select":
		return !selectValueMissing(n)
	case "input":
		return inputValid(n)
	}
	return true // a submit button has no constraints
}

func selectValueMissing(sel *Node) bool {
	if _, req := sel.Attr("required"); !req {
		return false
	}
	if selectMultiple(sel) || selectDisplaySize(sel) != 1 {
		for _, o := range selectRows(sel) {
			if o != nil && optionSelected(o) {
				return false
			}
		}
		return true
	}
	o := selectedOption(sel)
	if o == nil {
		return true
	}
	// The placeholder label option: the first option, a direct child of
	// the select, with an empty value.
	rows := selectRows(sel)
	if len(rows) > 0 && rows[0] == o && o.Parent == sel && optionValue(o) == "" {
		return true
	}
	return false
}

func optionValue(o *Node) string {
	if v, ok := o.Attr("value"); ok {
		return v
	}
	return collapseText(liveTextContent(o))
}

func requiredApplies(typ string) bool {
	switch typ {
	case "hidden", "range", "color", "submit", "image", "reset", "button":
		return false
	}
	return true
}

func inputValid(n *Node) bool {
	typ := inputType(n)
	_, req := n.Attr("required")
	switch typ {
	case "checkbox":
		return !req || isCheckedNode(n)
	case "radio":
		required := false
		for _, r := range radioGroup(n) {
			if isCheckedNode(r) {
				return true
			}
			if _, ok := r.Attr("required"); ok {
				required = true
			}
		}
		return !required
	}
	v := sanitizedValue(n, typ)
	if v == "" {
		return !(req && requiredApplies(typ))
	}
	switch typ {
	case "email":
		_, multi := n.Attr("multiple")
		if multi {
			for _, part := range strings.Split(v, ",") {
				if !validEmail(strings.Trim(part, " \t\n\f\r")) {
					return false
				}
			}
			return true
		}
		return validEmail(v)
	case "url":
		u, err := url.Parse(v)
		return err == nil && u.Scheme != "" && validURLScheme(u.Scheme)
	case "number", "range":
		f, _ := parseHTMLFloat(v)
		return numberInRange(n, typ, f) && stepMatches(n, typ, f)
	}
	return true
}

func validURLScheme(s string) bool {
	for i, r := range s {
		alpha := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		if i == 0 && !alpha || !(alpha || r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

// validEmail is HTML's "valid email address": local@domain, the local
// part from the atext set plus '.', each domain label 1–63 alphanumerics
// or hyphens not starting or ending with a hyphen.
func validEmail(s string) bool {
	at := strings.IndexByte(s, '@')
	if at <= 0 || at != strings.LastIndexByte(s, '@') || at == len(s)-1 {
		return false
	}
	for i := 0; i < at; i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(".!#$%&'*+/=?^_`{|}~-", c) >= 0) {
			return false
		}
	}
	for _, label := range strings.Split(s[at+1:], ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// numericLimits returns an input's minimum and maximum (NaN when absent);
// range has defaults 0 and 100.
func numericLimits(n *Node, typ string) (lo, hi float64) {
	lo, hi = math.NaN(), math.NaN()
	if typ == "range" {
		lo, hi = 0, 100
	}
	if v, ok := n.Attr("min"); ok {
		if f, ok := parseHTMLFloat(v); ok {
			lo = f
		}
	}
	if v, ok := n.Attr("max"); ok {
		if f, ok := parseHTMLFloat(v); ok {
			hi = f
		}
	}
	return lo, hi
}

// hasRangeLimitations: number with a min or max, range always.
func hasRangeLimitations(n *Node) bool {
	if n.Tag != "input" {
		return false
	}
	switch typ := inputType(n); typ {
	case "range":
		return true
	case "number":
		lo, hi := numericLimits(n, typ)
		return !math.IsNaN(lo) || !math.IsNaN(hi)
	}
	return false
}

func numberInRange(n *Node, typ string, f float64) bool {
	if typ == "range" {
		return true // range sanitization clamps into [min, max]
	}
	lo, hi := numericLimits(n, typ)
	if !math.IsNaN(lo) && !math.IsNaN(hi) && hi < lo {
		return true // reversed range: no underflow/overflow for number
	}
	return (math.IsNaN(lo) || f >= lo) && (math.IsNaN(hi) || f <= hi)
}

func stepMatches(n *Node, typ string, f float64) bool {
	if typ == "range" {
		return true // range sanitization snaps to the step
	}
	step := 1.0
	if v, ok := n.Attr("step"); ok {
		v = strings.TrimSpace(v)
		if strings.EqualFold(v, "any") {
			return true
		}
		if s, ok := parseHTMLFloat(v); ok && s > 0 {
			step = s
		}
	}
	base := 0.0
	if v, ok := n.Attr("min"); ok {
		if b, ok := parseHTMLFloat(v); ok {
			base = b
		}
	} else if v, ok := n.Attr("value"); ok {
		if b, ok := parseHTMLFloat(v); ok {
			base = b
		}
	}
	q := (f - base) / step
	return math.Abs(q-math.Round(q)) < 1e-9*math.Max(1, math.Abs(q))
}

// isInRangeNode / isOutOfRangeNode implement :in-range / :out-of-range:
// candidates with range limitations, by under/overflow.
func isInRangeNode(n *Node, want bool) bool {
	if !hasRangeLimitations(n) || !validationCandidate(n) {
		return false
	}
	typ := inputType(n)
	v := sanitizedValue(n, typ)
	if v == "" {
		return want
	}
	f, _ := parseHTMLFloat(v)
	return numberInRange(n, typ, f) == want
}

// validityState implements :valid (want true) / :invalid (want false) for
// candidates, forms and fieldsets.
func validityState(n *Node, want bool) bool {
	switch n.Tag {
	case "form":
		invalid := false
		walkElements(treeRoot(n), func(c *Node) bool {
			if c != n && validationCandidate(c) && formOwner(c) == n && !satisfiesConstraints(c) {
				invalid = true
				return false
			}
			return true
		})
		return invalid != want
	case "fieldset":
		invalid := false
		for _, c := range n.Children {
			walkElements(c, func(d *Node) bool {
				if validationCandidate(d) && !satisfiesConstraints(d) {
					invalid = true
					return false
				}
				return true
			})
			if invalid {
				break
			}
		}
		return invalid != want
	}
	if !validationCandidate(n) {
		return false
	}
	return satisfiesConstraints(n) == want
}

// directionality implements HTML element directionality: "rtl" or "ltr".
func directionality(n *Node) string {
	for ; n != nil; n = n.Parent {
		if n.Type != ElementNode {
			continue
		}
		d, _ := n.Attr("dir")
		d = strings.ToLower(strings.TrimSpace(d))
		switch {
		case d == "ltr" || d == "rtl":
			return d
		case d == "auto" || n.Tag == "bdi":
			// dir=auto (a <bdi> without a valid dir is auto too): the
			// first strong character, else ltr.
			if n.Tag == "textarea" || n.Tag == "input" && autoDirFromValue(inputType(n)) {
				if dir := firstStrongDir(controlValue(n)); dir != "" {
					return dir
				}
				return "ltr"
			}
			if dir := autoDirectionality(n); dir != "" {
				return dir
			}
			return "ltr"
		case n.Tag == "input" && inputType(n) == "tel":
			return "ltr"
		}
	}
	return "ltr"
}

// autoDirFromValue: the input types whose dir=auto reads the value (the
// HTML auto-directionality form-associated elements).
func autoDirFromValue(typ string) bool {
	switch typ {
	case "hidden", "text", "search", "tel", "url", "email", "password", "submit", "reset", "button":
		return true
	}
	return false
}

// autoDirectionality scans n's text in tree order, skipping descendants
// that set their own direction (a dir attribute, bdi) and script/style/
// textarea content, for the first strong character.
func autoDirectionality(n *Node) string {
	if len(n.Children) == 0 && n.live != nil {
		return firstStrongDir(n.live.text) // text set without a text node
	}
	for _, c := range n.Children {
		switch c.Type {
		case TextNode:
			if d := firstStrongDir(c.Text); d != "" {
				return d
			}
		case ElementNode:
			if d, _ := c.Attr("dir"); validDir(d) || c.Tag == "bdi" {
				continue
			}
			switch c.Tag {
			case "script", "style", "textarea":
				continue
			}
			if d := autoDirectionality(c); d != "" {
				return d
			}
		}
	}
	return ""
}

func firstStrongDir(s string) string {
	for _, r := range s {
		p, _ := bidi.LookupRune(r)
		switch p.Class() {
		case bidi.L:
			return "ltr"
		case bidi.R, bidi.AL:
			return "rtl"
		}
	}
	return ""
}

// formStateAttr reports whether a change to attribute name can change the
// form state of elements other than the one carrying it (form and
// fieldset validity, a radio group, a select's default option, an
// auto-direction ancestor).
func formStateAttr(name string) bool {
	switch name {
	case "type", "checked", "selected", "disabled", "required", "readonly",
		"value", "min", "max", "step", "multiple", "size", "name", "form", "dir":
		return true
	}
	return false
}

// usesFormState reports whether any author or framework rule uses a
// form-state pseudo-class.
func (eng *StyleEngine) usesFormState() bool {
	if eng.sheet != nil && eng.sheet.HasFormState {
		return true
	}
	frameworkCSS.mu.RLock()
	defer frameworkCSS.mu.RUnlock()
	return frameworkCSS.formState
}

// textEdited is the backing text control's change hook: the author's
// input handler, datalist re-filtering, and form-state restyles.
func (e *El) textEdited(s string) {
	if e.ev().onInput != nil {
		e.ev().onInput(s)
	}
	e.refreshSuggestions(s)
	e.valueChanged()
}

// valueChanged restyles for a control whose current value changed (the
// user typed, a script set .value, a select moved): its own value-
// dependent pseudo-classes and everything form-state ties to it.
func (e *El) valueChanged() {
	if e.engine == nil || !e.engine.usesFormState() {
		return
	}
	e.markDirty()
	e.formStateChanged()
}

// formStateChanged restyles the elements whose form-state match a change
// at e can flip beyond e's own subtree: the form owner and fieldset
// ancestors (:valid / :invalid), the rest of a radio group (:checked,
// :indeterminate, required), the owning select (option selectedness, its
// :valid), and auto-direction ancestors (:dir). A no-op unless some rule
// uses a form-state pseudo-class.
func (e *El) formStateChanged() {
	eng := e.engine
	if eng == nil || e.node == nil || !eng.usesFormState() {
		return
	}
	n := e.node
	mark := func(t *Node) {
		if t != nil && t != n && t.live != nil && t.live.engine == eng {
			eng.markDirtyKind(t.live, dirtySelf)
		}
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type != ElementNode {
			continue
		}
		switch p.Tag {
		case "fieldset", "form", "select", "optgroup":
			mark(p)
		default:
			if d, ok := p.Attr("dir"); ok && strings.EqualFold(strings.TrimSpace(d), "auto") || p.Tag == "bdi" {
				mark(p)
			}
		}
	}
	if form := formOwner(n); form != nil {
		mark(form)
	}
	if n.Tag == "input" && inputType(n) == "radio" {
		for _, r := range radioGroup(n) {
			mark(r)
		}
	}
	if n.Tag == "form" || n.Tag == "fieldset" {
		return // its subtree is already being restyled
	}
	// A submit button's insertion or type change moves :default.
	if isSubmitButton(n) {
		if form := formOwner(n); form != nil {
			walkElements(form, func(c *Node) bool {
				if isSubmitButton(c) {
					mark(c)
				}
				return true
			})
		}
	}
}

// liveTextContent is textContent that also sees a live element's text set
// directly on it (SetText keeps no text-node child).
func liveTextContent(n *Node) string {
	if len(n.Children) == 0 && n.live != nil {
		return n.live.text
	}
	var sb strings.Builder
	for _, c := range n.Children {
		switch c.Type {
		case TextNode:
			sb.WriteString(c.Text)
		case ElementNode:
			sb.WriteString(liveTextContent(c))
		}
	}
	return sb.String()
}

// validDir: a dir attribute in the ltr, rtl or auto state.
func validDir(d string) bool {
	switch strings.ToLower(strings.TrimSpace(d)) {
	case "ltr", "rtl", "auto":
		return true
	}
	return false
}
