// Package otelx holds OpenTelemetry helpers shared by titen modules. It is not public API.
//
// Lazy instruments follow the global MeterProvider: they are created on first use and re-created when the
// global changes (titen.Setup, or titentest swapping providers in a test), with a lock-free fast path.
package otelx
