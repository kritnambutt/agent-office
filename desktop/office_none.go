//go:build !bundled

package main

// office is empty in a build from a checkout: the app runs the agent-office beside it or on PATH.
var office []byte
