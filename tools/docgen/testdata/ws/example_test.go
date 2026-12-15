package ws_test

import (
	"fmt"

	"example.com/ws"
)

// Run doubles nothing.
func ExampleRun() {
	fmt.Println(ws.Run(2))
	// Output: 2
}

func ExampleServer_Start() {
	_ = ws.NewServer().Start()
}

func ExampleNewServer() {
	_ = newTestServer().Start()
}
