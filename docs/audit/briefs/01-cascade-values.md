# Module 1: CSS syntax, cascade and computed values

Scope:
- Parsing per CSS Syntax 3 (tokenizer, error recovery, escapes, comments, `!important`, nesting) and every at-rule: @media, @supports, @layer, @container, @font-face, @keyframes, @import, @property, @scope, @namespace, @page, @counter-style.
- Cascade per CSS Cascade 5/6: origins (UA/user/author/animation/transition), importance, cascade layers, specificity, order of appearance, inline style, `initial`/`inherit`/`unset`/`revert`/`revert-layer`, the `all` shorthand.
- Shorthand expansion for every shorthand the engine knows and the ones it lacks; invalid values; var() inside shorthands (pending-substitution values).
- Custom properties and var() (CSS Variables 1/2): guaranteed-invalid value, cycles, fallbacks, invalid at computed-value time, registered properties (@property / CSS.registerProperty), inheritance of custom properties.
- Value computation per CSS Values 4/5: every length unit (em, rem, ex, rex, cap, rcap, ch, rch, ic, ric, lh, rlh, vw/vh/vi/vb/vmin/vmax and their s/l/d variants, container units cq*, absolute units), percentages and their bases, calc()/min()/max()/clamp()/round()/mod()/rem()/sin()…/pow()/sqrt()/hypot()/log()/exp()/abs()/sign(), typed arithmetic, attr(), env(); computed vs used value per property.
- Inheritance and initial values for every property the engine supports (enumerate from Blink's css_properties.json5 and compare).
- The "0 means unset" representation in qui's Style and htmlcss ComputedStyle: list every field where an explicit zero, `none`, `auto` or `normal` cannot be expressed or is conflated.

Blink to read: core/css/parser/ (css_tokenizer.cc, css_parser_impl.cc, css_property_parser.cc, css_parsing_utils.cc), core/css/resolver/ (style_cascade.cc, cascade_map.cc, cascade_priority.h, cascade_expansion.cc, style_builder.cc, style_builder_converter.cc, style_resolver.cc), core/css/css_to_length_conversion_data.cc, core/css/css_math_expression_node.cc, core/css/css_variable_data.cc, core/css/properties/css_properties.json5.
Specs to read: css-syntax-3, css-cascade-5, css-cascade-6, css-variables-1, css-variables-2, css-values-4, css-values-5, css-conditional-3/4/5, css-nesting-1, css-properties-values-api (if present), mediaqueries-4/5.
