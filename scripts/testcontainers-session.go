//go:build ignore

// testcontainers-session prints the testcontainers session id that the test
// binaries of the go test process PID label their containers with
// (org.testcontainers.sessionId): testcontainers-go derives it, for every
// binary of one run, as the SHA-256 of "testcontainers-go:<pid>:<start time
// in ms>" of their parent, the go test process, by gopsutil's CreateTime.
// Run from api/, whose module provides gopsutil: go run
// ../scripts/testcontainers-session.go PID.
package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strconv"

	"github.com/shirou/gopsutil/v4/process"
)

func main() {
	pid, err := strconv.Atoi(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "usage: testcontainers-session PID")
		os.Exit(2)
	}
	p, err := process.NewProcess(int32(pid))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	created, err := p.CreateTime()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%x\n", sha256.Sum256([]byte(fmt.Sprintf("testcontainers-go:%d:%d", pid, created))))
}
