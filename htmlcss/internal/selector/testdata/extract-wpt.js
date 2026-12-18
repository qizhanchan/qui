// Extract selector parse cases from WPT testharness files by running their
// inline scripts against stub harness functions. Output: JSON array.
const fs = require('fs');
const vm = require('vm');
const out = [];
for (const file of process.argv.slice(2)) {
  const html = fs.readFileSync(file, 'utf8');
  const scripts = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)].map(m => m[1]);
  const base = file.split('/').slice(-2).join('/');
  const rec = (kind, sel, exp) => out.push({file: base, kind, sel, exp: exp === undefined || exp === null ? null : (Array.isArray(exp) ? exp : [exp])});
  const ctx = {
    test_valid_selector: (s, e, o) => rec(o && o.onlyWhenForgiving ? 'forgiving' : 'valid', s, e === undefined ? s : e),
    test_valid_forgiving_selector: (s, e) => rec('forgiving', s, e == null ? s : e),
    test_invalid_selector: (s) => rec('invalid', s),
    __ser: (s, e) => rec('valid', s, e),
    __inv: (s) => rec('invalid', s),
    __anb: (s, e) => e === 'parse error' ? rec('invalid', ':nth-child(' + s + ')') : rec('valid', ':nth-child(' + s + ')', ':nth-child(' + e + ')'),
    test: () => {}, assert_false: () => {}, assert_true: () => {},
    document: {getElementById: () => null, documentElement: {}},
  };
  vm.createContext(ctx);
  for (let s of scripts) {
    s = s.replace(/function assert_selector_serializes_to\(/g, 'function __x1(')
         .replace(/function assert_invalid_selector\(/g, 'function __x2(')
         .replace(/function testANB\(/g, 'function __x3(')
         .replace(/\bassert_selector_serializes_to\(/g, '__ser(')
         .replace(/\bassert_invalid_selector\(/g, '__inv(')
         .replace(/\btestANB\(/g, '__anb(');
    vm.runInContext(s, ctx);
  }
}
console.log(JSON.stringify(out, null, 0));
