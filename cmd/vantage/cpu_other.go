//go:build !unix

package main

func cpuSeconds() (user, sys float64) { return 0, 0 }
