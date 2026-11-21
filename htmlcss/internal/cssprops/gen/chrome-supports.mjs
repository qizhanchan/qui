// Records Chrome's CSS.supports(property, value) verdict for each candidate
// pair written by `CSSPROPS_CANDIDATES=… go test -run ChromeSupports`.
//
//   QUI_WEB_DIR=…/qui/widgets/scripts/web node gen/chrome-supports.mjs cand.json ../testdata/chrome_supports.json
//
// Uses the shared puppeteer launcher of qui's reference harnesses.
import fs from 'node:fs';
import path from 'node:path';

const web = process.env.QUI_WEB_DIR;
if (!web) throw new Error('set QUI_WEB_DIR to qui/widgets/scripts/web');
const {launchChrome} = await import(path.join(path.resolve(web), 'chrome.mjs'));
const [candFile, outFile] = process.argv.slice(2);
const cand = JSON.parse(fs.readFileSync(candFile, 'utf8'));

const browser = await launchChrome();
const page = await browser.newPage();
await page.setContent('<!doctype html><html><body></body></html>');
const version = await browser.version();
const verdicts = await page.evaluate((cand) =>
  cand.map((c) => ({p: c.p, v: c.v, ok: CSS.supports(c.p, c.v), src: c.src})), cand);
await browser.close();

verdicts.sort((a, b) => a.p < b.p ? -1 : a.p > b.p ? 1 : a.v < b.v ? -1 : a.v > b.v ? 1 : 0);
fs.writeFileSync(outFile, '[\n' + verdicts.map((v) => JSON.stringify(v)).join(',\n') + '\n]\n');
console.log(`${verdicts.length} verdicts from ${version}; ${verdicts.filter((v) => v.ok).length} valid`);
