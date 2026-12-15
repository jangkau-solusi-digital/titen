// Package testenv locates the local services integration tests run against (Postgres, Redis/Valkey, Kafka) and
// skips the calling test when one is unreachable, so `make test` passes on a machine with no services. Each address
// comes from a TITEN_TEST_* variable, with a default that matches CI. It is not public API.
package testenv
