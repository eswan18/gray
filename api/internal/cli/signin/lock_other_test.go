//go:build !darwin && !linux

package signin_test

import "testing"

func assertPrivate(*testing.T, string) {}
