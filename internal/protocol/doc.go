// Package protocol is the office's WebSocket protocol in Go: a type for every message a browser
// sends (ClientMsgs) and the office sends (ServerMsgs), generated from src/shared/protocol.ts,
// which stays the source of truth. When the TypeScript changes:
//
//	node --import tsx scripts/gen-go-protocol.ts   # schema.json, from the TypeScript
//	go generate ./internal/protocol                # protocol_gen.go, from schema.json
//
// tests/go-protocol.test.ts fails when schema.json is stale, and this package's tests when
// protocol_gen.go is. See internal/protocol/internal/gogen for how TypeScript shapes map to Go.
package protocol

//go:generate go run ./internal/gen
