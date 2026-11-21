package htmlcss

import (
	"fmt"
	"strings"
	"testing"
)

// BenchmarkRestyleMatrix measures one case per row of the "变更类型 × 重算范围"
// table in docs/audit/merged/02-selectors-invalidation.md §4: what each kind
// of mutation costs the style engine today, as counts per operation (see
// RestyleStats) next to time. The counts are the numbers to watch — RFC
// 0006 P4/P5 bring each row toward the table's Blink column — and the
// current ones are recorded in testdata/restyle-baseline.txt:
//
//	go test -run '^$' -bench RestyleMatrix -benchtime 200x ./htmlcss
//
// The document is body > 300 × .card (span.title, a, input) ≈ 1,200
// elements.

const matrixCards = 300

const matrixBaseCSS = `.card { padding: 4px } .title { color: #333333 } .on { color: #ff0000 } a { color: #0000ff }`

func matrixHTML(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `<div class="card" id="c%d"><span class="title">title %d</span><a href="#c%d">link</a><input class="field"></div>`, i, i, i)
	}
	return b.String()
}

type matrixRow struct {
	name string
	css  string // added to matrixBaseCSS
	// setup prepares the document and returns the operation; op(i) is
	// one mutation (the harness flushes after it).
	setup func(b *testing.B, d *invDoc) (op func(i int))
}

func matrixCard(d *invDoc, i int) *El { return kidsOf(d.root)[i] }

func matrixToggleClass(e *El, base, extra string) func(i int) {
	return func(i int) {
		if i%2 == 0 {
			e.SetClass(base + " " + extra)
		} else {
			e.SetClass(base)
		}
	}
}

var matrixRows = []matrixRow{
	{name: "LeafClass", // 叶子 class 切换，无 :has、无结构规则
		setup: func(b *testing.B, d *invDoc) func(int) {
			return matrixToggleClass(kidsOf(matrixCard(d, matrixCards/2))[0], "title", "on")
		}},
	{name: "LeafClassWithHas", // 同上，页面有 :has，但该 class 不在参数中
		css: `.zz:has(.yy) { color: #ff0000 }`,
		setup: func(b *testing.B, d *invDoc) func(int) {
			return matrixToggleClass(kidsOf(matrixCard(d, matrixCards/2))[0], "title", "on")
		}},
	{name: "HasArgClass", // class 在 :has 参数中（html:has(.open)）
		css: `body:has(.open) .title { color: #ff0000 }`,
		setup: func(b *testing.B, d *invDoc) func(int) {
			return matrixToggleClass(matrixCard(d, matrixCards/2), "card", "open")
		}},
	{name: "ContainerClass", // 容器 class（body.dark，规则 .dark .card）
		css: `.dark .card { background: #222222 }`,
		setup: func(b *testing.B, d *invDoc) func(int) {
			return func(i int) {
				if i%2 == 0 {
					d.root.SetClass("dark")
				} else {
					d.root.SetClass("")
				}
			}
		}},
	{name: "UnrelatedAttr", // 无关属性（data-*），无 :has
		setup: func(b *testing.B, d *invDoc) func(int) {
			card := matrixCard(d, matrixCards/2)
			return func(i int) { card.SetAttr("data-x", fmt.Sprint(i)) }
		}},
	{name: "Text", // 文本变更
		setup: func(b *testing.B, d *invDoc) func(int) {
			title := kidsOf(matrixCard(d, matrixCards/2))[0]
			return func(i int) { title.SetTextContent(fmt.Sprint("title ", i)) }
		}},
	{name: "InsertStructural", // 插删，结构规则相关
		css: `.card:nth-child(2n) { background: #eeeeee }`,
		setup: func(b *testing.B, d *invDoc) func(int) {
			return func(i int) {
				if i%2 == 0 {
					d.insertAt(d.root, 0, `<div class="card"><span class="title">new</span><a href="#">link</a><input class="field"></div>`)
				} else {
					d.removeAt(d.root, 0)
				}
			}
		}},
	{name: "InsertWithHas", // 插删，有 :has
		css: `body:has(.open) .title { color: #ff0000 }`,
		setup: func(b *testing.B, d *invDoc) func(int) {
			return func(i int) {
				if i%2 == 0 {
					d.insertAt(d.root, len(d.root.elementKids), `<div class="card"><span class="title">new</span><a href="#">link</a><input class="field"></div>`)
				} else {
					d.removeAt(d.root, len(d.root.elementKids)-1)
				}
			}
		}},
	{name: "HoverColor", // hover 链接（a:hover{color}）
		css: `a:hover { color: #ff0000 }`,
		setup: func(b *testing.B, d *invDoc) func(int) {
			a := kidsOf(matrixCard(d, matrixCards/2))[1]
			return func(i int) { hover(a, i%2 == 0) }
		}},
	{name: "HoverLayout", // hover 改布局（.card:hover 的后代改 padding）
		css: `.card:hover .title { padding: 6px; display: block }`,
		setup: func(b *testing.B, d *invDoc) func(int) {
			card := matrixCard(d, matrixCards/2)
			return func(i int) { hover(card, i%2 == 0) }
		}},
	{name: "FocusInput", // focus 输入框
		css: `.card:focus-within .title { padding: 6px; display: block } input:focus { color: #ff0000 }`,
		setup: func(b *testing.B, d *invDoc) func(int) {
			in1 := kidsOf(matrixCard(d, matrixCards/2))[2]
			in2 := kidsOf(matrixCard(d, matrixCards/2+1))[2]
			return func(i int) {
				if i%2 == 0 {
					in1.RequestFocus()
				} else {
					in2.RequestFocus()
				}
			}
		}},
}

func BenchmarkRestyleMatrix(b *testing.B) {
	html := matrixHTML(matrixCards)
	for _, row := range matrixRows {
		b.Run(row.name, func(b *testing.B) {
			d := newInvDoc(b, html, matrixBaseCSS+" "+row.css)
			op := row.setup(b, d)
			// One warm-up round trip, so lazily linked state (focus hooks,
			// state triggers) is in place before counting.
			op(0)
			op(1)
			d.eng.FlushPendingStyles()
			d.eng.ResetStats()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				op(i)
				d.eng.FlushPendingStyles()
			}
			b.StopTimer()
			reportStats(b, d.eng.Stats())
		})
	}
}

// reportStats reports the RestyleStats counters per operation.
func reportStats(b *testing.B, s RestyleStats) {
	n := float64(b.N)
	b.ReportMetric(float64(s.Invalidations)/n, "invalidations/op")
	b.ReportMetric(float64(s.Restyled)/n, "restyled/op")
	b.ReportMetric(float64(s.Cascades)/n, "cascades/op")
	b.ReportMetric(float64(s.Applied)/n, "applied/op")
	b.ReportMetric(float64(s.Relayouts)/n, "relayouts/op")
	b.ReportMetric(float64(s.FullRestyles)/n, "full/op")
}
