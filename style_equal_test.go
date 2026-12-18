package qui

import (
	"reflect"
	"testing"
	"unsafe"
)

// Every field of Style (and of its Font) takes part in stylesEqual: a
// field added without a comparison would let SetStyle drop a change.
func TestStylesEqualCoversFields(t *testing.T) {
	var perturb func(v reflect.Value) bool
	perturb = func(v reflect.Value) bool {
		if v.CanAddr() && !v.CanSet() { // an unexported field (Color.themeDefault)
			v = reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
		}
		switch v.Kind() {
		case reflect.Bool:
			v.SetBool(true)
		case reflect.Float32, reflect.Float64:
			v.SetFloat(1.5)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			v.SetInt(1)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			v.SetUint(1)
		case reflect.String:
			v.SetString("x")
		case reflect.Slice:
			el := reflect.New(v.Type().Elem()).Elem()
			perturb(el)
			v.Set(reflect.Append(reflect.MakeSlice(v.Type(), 0, 1), el))
		case reflect.Map:
			m := reflect.MakeMap(v.Type())
			k, el := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
			perturb(k)
			perturb(el)
			m.SetMapIndex(k, el)
			v.Set(m)
		case reflect.Struct, reflect.Array:
			return false // walked field by field
		default:
			t.Fatalf("Style holds a %s: teach stylesEqual and this test", v.Kind())
		}
		return true
	}
	var walk func(path string, get func(s *Style) reflect.Value)
	walk = func(path string, get func(s *Style) reflect.Value) {
		var a, b Style
		v := get(&b)
		if perturb(v) {
			if stylesEqual(&a, &b) {
				t.Errorf("stylesEqual ignores %s", path)
			}
			c := b.Clone()
			if !stylesEqual(&b, &c) {
				t.Errorf("stylesEqual: a clone differs in %s", path)
			}
			return
		}
		switch v.Kind() {
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				i := i
				walk(path+"."+v.Type().Field(i).Name, func(s *Style) reflect.Value { return get(s).Field(i) })
			}
		case reflect.Array:
			for i := 0; i < v.Len(); i++ {
				i := i
				walk(path, func(s *Style) reflect.Value { return get(s).Index(i) })
			}
		}
	}
	walk("Style", func(s *Style) reflect.Value { return reflect.ValueOf(s).Elem() })
}
