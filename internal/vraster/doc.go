// Package vraster is a vector rasterizer built around sparse strips, the
// model of Vello's hybrid renderer: a path is flattened to line segments in
// device space, the segments are binned into rows of 4-pixel-high tiles,
// and each row becomes strips (runs of columns with per-pixel coverage, one
// byte per pixel) and solid spans (runs the path covers fully). Fine
// rasterization then only has to paint strips and spans — on the CPU here,
// and the same strips, spans and layer commands are what a GPU backend
// uploads and draws as instanced quads.
//
// Drawing goes through Context, whose operations are the ones a GPU scene
// encodes: FillPath with a Paint (solid color, linear or two-point conical
// gradient, image), and a layer stack — PushLayer (opacity, blend mode),
// PushClip (a path's coverage intersected into the clip), mask layers
// (luminance or alpha) and PopLayer. Layers are premultiplied 8-bit RGBA,
// sized to their bounds in device space.
//
// The package imports nothing from the module, so any layer (svg, the
// engine's render backend) can build on it.
package vraster
