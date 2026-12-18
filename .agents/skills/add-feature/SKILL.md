---
name: add-feature
description: Use when adding a new feature, message, window or 3D object to Hive Deck (client or Go office). Says where its pieces go so it plugs into the registries instead of growing main.ts, office.go, the store or protocol.ts. Not for small fixes inside an existing feature.
---

# Add a feature

Read `docs/code-layout.md` first; this is its checklist. A feature is a folder of its own plus one
line in each list it joins. If you're editing the middle of `src/client/main.ts`,
`internal/office/office.go`, the state store or `src/shared/protocol.ts`, it belongs somewhere else.

1. **Messages** in a protocol domain file `src/shared/protocol/<domain>.ts`. A new domain file
   also goes in `protocol.ts` (`import type`, `export *`, its members of the unions).
2. **Go side**: `node --import tsx scripts/gen-go-protocol.ts` and `go generate ./internal/protocol`;
   a handler file `internal/office/<name>.go` that registers in `init` with `handle(...)`; its field
   in `views.go` if arrivals need its state. What a floor keeps is its own package in `internal/`.
3. **State slice** `src/client/state/slices/<name>.ts`, added at the end of `SLICES`.
4. **Client** `src/client/features/<name>/index.ts` with `install<Name>(ctx, deps)` (plus
   `controller.ts`, `world.ts`, `sound.ts`, `ui.ts` + `ui.css` as needed), and its line in `main.ts`.
   Import `Ctx` as a type; never import `main.ts`.
5. **Usables and fixtures**: `ctx.interactions.define('<kind>', ...)` in the file that augments
   `InteractKinds`; fixtures via `Fixture<'<field>'>` and a line in `floorPlan()`.
6. **UI rules**: every modal has a top-right ✕, and closing by ✕ or Esc returns straight to
   mouse-look. Menus and chrome look like a normal web app; only the 3D scene is cartoony.
7. **New agent provider**: one adapter in `internal/providers/` (see "Adding an agent provider" in
   `docs/code-layout.md`) and its row in `src/shared/providers.ts`.

Keep every `src/` file under the 600-line budget (`tests/size.test.ts`), then follow verify-change
and ship-pr.
