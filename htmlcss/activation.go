package htmlcss

import (
	"strings"

	"github.com/qizhanchan/qui/widgets"
)

// Click activation for a script host (HTML §"activation behavior";
// Chromium's HTMLInputElement legacy-pre-activation and HTMLLabelElement
// DefaultEventHandler). In a scripted document the click event a page
// listens for comes first and can cancel what the click does: a checkbox
// is toggled before its click is dispatched — listeners see the new state —
// and toggled back if one called preventDefault; only then do input and
// change fire. A label clicks its control after its own click went
// through. The native controls toggled on the mouse press instead, before
// any listener ran, and a label activated its control without a click on
// it — a page cancelling the click, or one waiting for its change event
// (Bilibili's danmaku switch), saw something else than in Chrome.

// SetScriptActivation hands clicks' activation behavior to the script
// host: checkboxes and radios no longer toggle on a press of their own,
// and labels no longer activate their controls; the host does both when
// it dispatches the click (PreActivate, LabelControl). Set it before the
// document's controls are built.
func (eng *StyleEngine) SetScriptActivation(on bool) {
	eng.scriptActivation = on
	var walk func(e *El)
	walk = func(e *El) {
		switch w := e.ctl().backing.(type) {
		case *widgets.CheckBox:
			w.NoPressToggle = on
		case *widgets.RadioButton:
			w.NoPressToggle = on
		}
		for _, k := range e.elementKids {
			if c, ok := k.(*El); ok {
				walk(c)
			}
		}
	}
	if eng.root != nil {
		walk(eng.root)
	}
}

// Activation is what PreActivate did, for the host to finish or undo once
// the click was dispatched.
type Activation struct {
	el         *El
	radio      bool
	wasChecked bool
	prevRadio  *El // the group's checked radio before
}

// PreActivate runs e's legacy-pre-activation behavior for a click — a
// checkbox flips, a radio becomes checked — and returns what to undo; nil
// when e is not an enabled checkbox or radio. Changing the state this way
// fires nothing (the host fires input and change: Activation.Changed).
func (e *El) PreActivate() *Activation {
	if e == nil || e.tag != "input" {
		return nil
	}
	if _, disabled := e.attrs["disabled"]; disabled {
		return nil
	}
	t := strings.ToLower(e.attrs["type"])
	if t != "checkbox" && t != "radio" {
		return nil
	}
	e.ensureBacking()
	a := &Activation{el: e, radio: t == "radio", wasChecked: e.Checked()}
	if a.radio {
		a.prevRadio = e.checkedRadioPeer()
		e.SetChecked(true)
	} else {
		e.SetChecked(!a.wasChecked)
	}
	return a
}

// Undo restores the state before PreActivate: the click was cancelled.
func (a *Activation) Undo() {
	if a == nil {
		return
	}
	if !a.radio {
		a.el.SetChecked(a.wasChecked)
		return
	}
	if a.prevRadio != nil {
		a.prevRadio.SetChecked(true)
	} else {
		a.el.SetChecked(false)
	}
}

// Changed reports whether the click changed the control: input and change
// are owed (a checkbox always; a radio when it was not checked before).
func (a *Activation) Changed() bool {
	return a != nil && (!a.radio || !a.wasChecked)
}

// checkedRadioPeer is the checked radio of e's group, e included.
func (e *El) checkedRadioPeer() *El {
	if e.engine != nil {
		if st := e.engine.radioGroups[e.attrs["name"]]; st != nil {
			for _, m := range st.members {
				if m.Checked() {
					return m
				}
			}
			return nil
		}
	}
	if e.Checked() {
		return e
	}
	return nil
}

// LabelControl is the control a <label> clicks: its for= target, or the
// first labelable element it contains. Nil for other elements.
func (e *El) LabelControl() *El {
	if e == nil || e.tag != "label" {
		return nil
	}
	if id := strings.TrimSpace(e.attrs["for"]); id != "" {
		return e.findByID(id)
	}
	return e.labeledControl()
}

// IsInteractiveContent reports whether e is interactive content (HTML
// §3.2.5.2.7), as Chromium's HTMLElement::IsInteractiveContent overrides
// answer: a click inside one is its own, not the enclosing label's.
func (e *El) IsInteractiveContent() bool {
	if e == nil {
		return false
	}
	switch e.tag {
	case "button", "select", "textarea", "label", "details", "embed", "iframe":
		return true
	case "input":
		return strings.ToLower(e.attrs["type"]) != "hidden"
	case "a":
		_, ok := e.attrs["href"]
		return ok
	case "img", "object":
		_, ok := e.attrs["usemap"]
		return ok
	case "video", "audio":
		_, ok := e.attrs["controls"]
		return ok
	}
	return false
}
