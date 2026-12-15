package ws

import "example.com/ws/log"

// Limits.
const (
	Max   = 10
	Limit = 5
)

// Run runs once.
func Run(n int) int {
	log.Info("run")
	return n
}

// Old is the previous Run.
//
// Deprecated: use Run.
func Old() {}

// Server serves.
type Server struct {
	// Addr is the listen address.
	Addr string
	port int
}

// NewServer returns a Server.
func NewServer() *Server { return &Server{port: 1} }

// Start starts s.
func (s *Server) Start() error { return nil }
