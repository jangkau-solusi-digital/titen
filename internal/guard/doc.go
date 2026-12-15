// Package guard holds the client-side protection pieces shared by titen's HTTP and gRPC clients: in-flight call
// tracking for Shutdown, waiting for a rate-limit slot, and a throttle for repetitive log lines. It is not public
// API.
package guard
