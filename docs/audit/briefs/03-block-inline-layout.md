# Module 3: block and inline formatting, positioning, sizing, overflow, tables

Layout is spread across htmlcss/el.go (El.Measure/Layout, buildFlow, block flow, margins, floats, positioning), htmlcss/table.go, the qui root (layout.go, layout_absolute.go, layout_flow*.go, layout_measure_cache.go, other layout_*.go), widgets/ (inline_box*.go for inline formatting, scroll*.go for overflow) and internal/typeset (line breaking, bidi, shaping, inline layout).

Scope:
- Block layout: width/height resolution with auto margins, min/max, box-sizing, percentages and indefinite bases; margin collapsing in all cases (through empty blocks, clearance, parent/child, BFC roots); floats, clear and BFC avoidance; display types (block, inline, inline-block, flow-root, contents, none, list-item) and the two-value display syntax.
- Intrinsic sizing (min-content/max-content/fit-content contributions, CSS Sizing 3/4), aspect-ratio, replaced elements and object-fit/object-position.
- Positioning (CSS Position 3): relative, absolute with every inset combination and the static position, fixed and its containing block under transform/filter/contain/will-change, sticky; z-index and stacking contexts insofar as they affect layout and hit testing.
- Overflow (CSS Overflow 3): clip vs hidden vs auto/scroll, scrollable overflow area, scrollbar-gutter, overflow on the root/body propagation.
- Inline formatting (CSS Inline 3, CSS Text 3): line boxes, vertical-align, baseline alignment, line-height including `normal` and the strut, inline-block baselines, white-space and its longhands, text-align (start/end/justify/match-parent), text-indent, word-break/overflow-wrap/line-break/hyphens, bidi.
- Tables (CSS Tables 3 and CSS 2.2 §17): auto and fixed layout, border-collapse, row/colspan, captions, baselines. Lists and markers (CSS Lists 3).
- Writing modes and logical properties: support level.
- Architecture: Blink LayoutNG (constraint space → immutable fragment tree, LayoutResult caching, margin struts, baselines, fragmentation) versus qui's widget Measure/Layout with measure caches. Call out spec concepts qui's model cannot express (available-size kinds definite/indefinite/min-content/max-content, percentage bases, margin struts, baselines, fragmentation).

Blink to read: core/layout/block_layout_algorithm.cc, block_node.cc, margin_strut.h, constraint_space*.h, length_utils.cc, inline/ (inline_node.cc, line_breaker.cc, inline_layout_algorithm.cc, inline_box_state.cc), exclusions/, out_of_flow_layout_part.cc, layout_box.cc (sticky/overflow parts), table/, list/.
Specs to read: css2 (visual formatting model, visudet, visuren, tables, box), css-display-3, css-box-4, css-sizing-3/4, css-position-3, css-overflow-3, css-inline-3, css-text-3, css-tables-3, css-lists-3, css-logical-1, css-writing-modes-4, css-align-3 (block alignment parts).
