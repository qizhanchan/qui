# Module 4: flexbox, grid and box alignment

Flex is qui's FlexLayout (qui root layout_flex.go and related layout_*.go); htmlcss maps CSS to it in apply.go, el.go and compute.go. Grid: htmlcss/grid.go plus any qui root grid layout (layout_grid*.go). Alignment (justify-*/align-*/place-*, gaps) spans these.

Scope:
- CSS Flexbox 1: map every step of §9 (line length determination, flex base size and hypothetical main size with definite/indefinite rules, line collection, resolving flexible lengths with the min/max violation loop, cross sizes, stretch, baselines, auto margins, alignment) and §4.5 automatic minimum size, §9.9 intrinsic sizes, percentages in flex items, `order`, `flex-wrap: wrap-reverse`, column flex with indefinite heights, absolutely positioned flex children — to qui code, or note it absent/deviating.
- CSS Grid 2: placement algorithm (auto-flow incl. dense, implicit tracks, named lines and areas, spans, negative indices), track sizing algorithm (intrinsic, flexible fr, minmax, fit-content, auto-fill/auto-fit, percentages), subgrid, gaps, alignment and baselines, absolutely positioned grid children, grid items' automatic minimum size, masonry (note only).
- CSS Box Alignment 3 for flex, grid and block (safe/unsafe, baseline sets, normal/stretch, last baseline).
- Architecture: how FlexLayout's API (Grow/Shrink/Basis/BasisAuto/NoShrink, CSSSizing flag, widget Measure, the "0 means unset" fields) can or cannot express the spec inputs; compare with Blink's FlexItem / ConstraintSpace and GridItemData / GridSizingTrackCollection.

Blink to read: core/layout/flex/ (flex_layout_algorithm.cc, flex_line_breaker.cc, line_flexer.cc, flex_item.h), core/layout/grid/ (README.md, grid_layout_algorithm.cc, grid_line_resolver.cc, grid_item.cc, grid_data.h, grid_layout_utils.cc, subgrid parts), core/layout/length_utils.cc, core/style/ (computed_style_base.json5 / style_self_alignment_data.h).
Specs to read: css-flexbox-1, css-grid-2, css-grid-3 (note only), css-align-3, css-sizing-3, css-gaps-1.
