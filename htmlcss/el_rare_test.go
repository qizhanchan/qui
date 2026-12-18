package htmlcss

import (
	"fmt"
	"os"
	"reflect"
	"testing"
)

// The read accessors of El's side structs (el_rare.go) hand out shared
// zero values: a write through one would change every element that has no
// struct of its own. Whatever the tests ran, they must still be zero.
func TestMain(m *testing.M) {
	code := m.Run()
	for name, bad := range map[string]bool{
		"zeroEv":    !reflect.DeepEqual(zeroEv, elEv{}),
		"zeroCtl":   !reflect.DeepEqual(zeroCtl, elCtl{selectedIdx: -1, defaultSelectedIdx: -1}),
		"zeroMedia": !reflect.DeepEqual(zeroMedia, elMedia{}),
		"zeroSdom":  !reflect.DeepEqual(zeroSdom, elSdom{}),
		"zeroGen":   !reflect.DeepEqual(zeroGen, elGen{}),
		"zeroScr":   !reflect.DeepEqual(zeroScr, elScr{}),
		"zeroLay":   !reflect.DeepEqual(zeroLay, elLay{}),
	} {
		if bad {
			fmt.Fprintf(os.Stderr, "FAIL: %s was written through a read accessor (el_rare.go)\n", name)
			code = 1
		}
	}
	os.Exit(code)
}

// An element with nothing rare set allocates none of the side structs, and
// stays within the 1792-byte size class.
func TestPlainElementsAllocateNoSideStructs(t *testing.T) {
	if n := reflect.TypeOf(El{}).Size(); n > 1792 {
		t.Errorf("El is %d bytes: over the 1792-byte size class", n)
	}
	_, _, el := foldFixture(t)
	for id, e := range el {
		if e.evp != nil || e.ctlp != nil || e.mediap != nil || e.sdomp != nil || e.genp != nil || e.scrp != nil || e.layp != nil {
			t.Errorf("#%s (%s) allocated side structs: ev=%v ctl=%v media=%v sdom=%v gen=%v scr=%v lay=%v", id, e.tag,
				e.evp != nil, e.ctlp != nil, e.mediap != nil, e.sdomp != nil, e.genp != nil, e.scrp != nil, e.layp != nil)
		}
	}
}
