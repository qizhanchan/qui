// Records the layout geometry of each fixture under htmlcss/testdata/layout/
// in real Chrome, writing <name>.golden.json next to the fixture.
// htmlcss/dom_layout_test.go renders the same page through htmlcss and diffs
// every element's box against these goldens, so the goldens are committed
// and `go test` never needs Chrome.
//
// A fixture is one file, <name>.html: plain HTML + <style>, parsed as-is by
// htmlcss. Every element with an id is recorded as its border box from
// getBoundingClientRect, in page coordinates: [x, y, w, h], rounded to
// 1/100 px. Fixtures set font-family 'GoRegular', which they @font-face-load
// from widgets/scripts/web/go-regular.ttf; the Go test registers the same
// face under that name, so text-driven sizes come from identical metrics.
// An element's data-tol attribute widens the Go side's tolerance for it.
//
// Beyond border boxes the golden records, where measurable:
//   - "text": the element's own text fragments — the client rects of its
//     direct child text nodes (Range.getClientRects), merged per line box
//     into one [x, y, w, h] each, top to bottom;
//   - "scroll": [scrollWidth, scrollHeight] of every element whose
//     overflow-x or overflow-y is not visible;
//   - "baseline": the page y of the element's first line's baseline, for
//     block containers and inline boxes whose first content is text. It is
//     read off a zero-size inline-block probe (whose baseline is its bottom
//     edge) put in front of that text, after everything else is measured.
// Goldens recorded before these fields existed simply lack them, and the Go
// side compares a field only where the golden has it. The header names the
// exact Chromium build (Browser.getVersion's product and revision).
//
// GOLDEN_OUT=<dir> writes the goldens there instead of next to the
// fixtures (to check a re-record against the committed goldens).
//
// Regenerate (needs Chrome and `npm ci` in widgets/scripts/web, see
// chrome.mjs):
//   REFRESH_REF=1 go test ./htmlcss -run DOMLayout
// which runs: node widgets/scripts/web/dom-layout.mjs [fixture-name ...]

import {launchChrome} from './chrome.mjs';
import {fileURLToPath, pathToFileURL} from 'node:url';
import path from 'node:path';
import fs from 'node:fs/promises';
import {createRequire} from 'node:module';
const require = createRequire(process.env.QUI_WEB_DIR
  ? path.resolve(process.env.QUI_WEB_DIR, 'package.json') : import.meta.url);
const puppeteer = require('puppeteer-core');

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const fixtureDir = path.resolve(__dirname, '../../../htmlcss/testdata/layout');
// Must match domLayoutViewport in htmlcss/dom_layout_test.go.
const VIEWPORT = {width: 640, height: 480, deviceScaleFactor: 1};
const outDir = process.env.GOLDEN_OUT ? path.resolve(process.env.GOLDEN_OUT) : fixtureDir;

// Runs in the page. Kept self-contained: it is serialized.
function measure() {
  const r2 = (v) => Math.round(v * 100) / 100;
  const boxes = {}, text = {}, scroll = {}, baseline = {};
  const elements = []; const visit = root => {for (const el of root.querySelectorAll('*')) {if (el.id) elements.push(el); if (el.shadowRoot) visit(el.shadowRoot);}}; visit(document);
  for (const el of elements) {
    const b = el.getBoundingClientRect();
    boxes[el.id] = [r2(b.left + scrollX), r2(b.top + scrollY), r2(b.width), r2(b.height)];
  }
  // Own text fragments, one merged rect per line box.
  for (const el of elements) {
    const lines = [];
    for (const n of el.childNodes) {
      if (n.nodeType !== Node.TEXT_NODE || !/\S/.test(n.data)) continue;
      const range = document.createRange();
      range.selectNodeContents(n);
      for (const r of range.getClientRects()) {
        if (r.width <= 0 || r.height <= 0) continue;
        const left = r.left + scrollX, top = r.top + scrollY, right = left + r.width, bottom = top + r.height;
        const ln = lines.find((l) => Math.abs(l.top - top) < 0.5 && Math.abs(l.bottom - bottom) < 0.5);
        if (ln) {
          ln.left = Math.min(ln.left, left); ln.right = Math.max(ln.right, right);
        } else {
          lines.push({left, top, right, bottom});
        }
      }
    }
    if (lines.length) {
      lines.sort((a, b) => a.top - b.top || a.left - b.left);
      text[el.id] = lines.map((l) => [r2(l.left), r2(l.top), r2(l.right - l.left), r2(l.bottom - l.top)]);
    }
  }
  // Replaced elements and form controls: their UA overflow (clip) is no
  // scroll container, and their text is not laid out in their own lines.
  const replaced = new Set(['BUTTON', 'INPUT', 'SELECT', 'TEXTAREA', 'OPTION', 'IMG', 'svg', 'VIDEO', 'AUDIO', 'CANVAS', 'IFRAME', 'OBJECT', 'EMBED', 'PICTURE', 'TITLE', 'STYLE', 'SCRIPT']);
  for (const el of elements) {
    const cs = getComputedStyle(el);
    if (cs.display !== 'none' && !replaced.has(el.tagName) && (cs.overflowX !== 'visible' || cs.overflowY !== 'visible')) {
      scroll[el.id] = [el.scrollWidth, el.scrollHeight];
    }
  }
  // First baselines, last: the probe is a DOM change (removed again).
  const flowDisplays = new Set(['block', 'inline', 'inline-block', 'list-item', 'flow-root', 'table-cell', 'table-caption']);
  for (const el of elements) {
    const cs = getComputedStyle(el);
    if (!flowDisplays.has(cs.display) || replaced.has(el.tagName) || el.getClientRects().length === 0) continue;
    let first = null;
    for (const n of el.childNodes) {
      if (n.nodeType === Node.COMMENT_NODE) continue;
      if (n.nodeType === Node.TEXT_NODE && !/\S/.test(n.data)) continue;
      first = n;
      break;
    }
    if (!first || first.nodeType !== Node.TEXT_NODE) continue;
    const lead = first.data.search(/\S/);
    const at = lead > 0 ? first.splitText(lead) : first;
    const probe = document.createElement('span');
    probe.style.cssText = 'display:inline-block!important;width:0!important;height:0!important;margin:0!important;' +
      'padding:0!important;border:0!important;vertical-align:baseline!important;float:none!important;position:static!important';
    el.insertBefore(probe, at);
    baseline[el.id] = r2(probe.getBoundingClientRect().bottom + scrollY);
    probe.remove();
    el.normalize();
  }
  return {boxes, text, scroll, baseline};
}

async function main() {
  let names = process.argv.slice(2);
  if (names.length === 0) {
    names = (await fs.readdir(fixtureDir))
      .filter((f) => f.endsWith('.html'))
      .map((f) => f.slice(0, -'.html'.length));
  }
  const endpoint = process.env.CHROME_URL;
  if (endpoint) {
    const url = new URL(endpoint);
    if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) throw new Error('invalid Chrome DevTools URL');
  }
  const browser = endpoint
    ? await puppeteer.connect({browserURL: endpoint, defaultViewport: null})
    : await launchChrome(['--font-render-hinting=none']);
  const context = endpoint ? await browser.createBrowserContext() : null;
  try {
    for (const name of names.sort()) {
      const page = await (context || browser).newPage();
      page.on('pageerror', (e) => console.log(`  [pageerror] ${e.message}`));
      page.on('requestfailed', (r) => console.log(`  [requestfailed] ${r.url()} :: ${r.failure()?.errorText}`));
      await page.setViewport(VIEWPORT);
      await page.goto(pathToFileURL(path.join(fixtureDir, `${name}.html`)).toString(), {waitUntil: 'load'});
      const loaded = await page.evaluate(async () => {
        // Load it even on a page with no text, which would never fetch it.
        await document.fonts.load('16px GoRegular');
        return document.fonts.check('16px GoRegular');
      });
      if (!loaded) throw new Error(`${name}: GoRegular did not load — check the @font-face url`);
      const {boxes, text, scroll, baseline} = await page.evaluate(measure);
      const cdp = await page.createCDPSession();
      const {product, revision} = await cdp.send('Browser.getVersion');
      await cdp.detach();
      await page.close();
      const out = path.join(outDir, `${name}.golden.json`);
      // One line per element keeps golden diffs readable.
      const section = (key, m) => {
        const lines = Object.entries(m).map(([id, v]) => `  ${JSON.stringify(id)}: ${JSON.stringify(v)}`);
        return lines.length ? `,
 ${JSON.stringify(key)}: {
${lines.join(',\n')}
 }` : '';
      };
      await fs.writeFile(out, `{
 "fixture": ${JSON.stringify(name)},
 "chrome": ${JSON.stringify(await browser.version())},
 "chromium": ${JSON.stringify({product, revision})},
 "viewport": [${VIEWPORT.width}, ${VIEWPORT.height}]${section('boxes', boxes)}${section('text', text)}${section('scroll', scroll)}${section('baseline', baseline)}
}
`);
      console.log(`wrote ${out} (${Object.keys(boxes).length} boxes, ${Object.keys(text).length} texts, ` +
        `${Object.keys(scroll).length} scrolls, ${Object.keys(baseline).length} baselines)`);
    }
  } finally {
    if (context) {
      try { await context.close(); } finally { browser.disconnect(); }
    } else {
      await browser.close();
    }
  }
}

await main();
