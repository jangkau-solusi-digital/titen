// Package bulkhead caps the requests a titen server works on at once. A request waits a very short time for a free
// slot and is then shed: under overload a fast rejection keeps goodput at capacity, a long queue makes every request
// slow. It is not public API.
package bulkhead
