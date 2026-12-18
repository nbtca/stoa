# Notes for coding agents

## Where decisions live

- [#8](https://github.com/m1ngsama/stoa/issues/8) holds the architecture, the plan, the decisions made, and the open questions. Read it before changing the design.
- #1 to #7 are source studies of Galene, LiveKit, mediasoup, Jitsi Videobridge, extension points, web clients, and recording. Their `file:line` references point at the commits listed in the first comment on #8.
- Track new work in issues, not in files in this repository.

## Server rules

- Each room and each participant owns its state through one goroutine that drains its `queue`. Change another actor's state only by pushing a closure to its queue. Never take a lock on another actor.
- The interceptor registry holds only NACK and RTCP reports, plus the TWCC sender on publisher connections so browsers start their high simulcast encoding quickly. Do not call `RegisterDefaultInterceptors`; see #5 for the per-packet cost.
- Use Galene 1.2.2 on the same machine as the performance baseline. A change to forwarding must not raise CPU or memory per participant above it.

## Checks

Run all of these before committing:

```sh
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -race ./...
vp check
vp run web#test
vp run size
vp run e2e
```

<!--VITE PLUS START-->

# Using Vite+, the Unified Toolchain for the Web

This project is using Vite+, a unified toolchain built on top of Vite, Rolldown, Vitest, tsdown, Oxlint, Oxfmt, and Vite Task. Vite+ wraps runtime management, package management, and frontend tooling in a single global CLI called `vp`. Vite+ is distinct from Vite, and it invokes Vite through `vp dev` and `vp build`. Run `vp help` to print a list of commands and `vp <command> --help` for information about a specific command.

Docs are local at `node_modules/vite-plus/docs` or online at https://viteplus.dev/guide/.

## Built-in Commands vs Scripts

`vp <name>` runs a built-in command. `vp run <name>` runs a `package.json` script or a `vite.config.ts` task. Scripts cannot overwrite built-ins, so `vp dev` and `vp run dev` may do different things. Check `package.json` and `vite.config.ts` first, and run `vp run <name>` when the project defines a script or task with that name.

## Running Scripts

Run TypeScript and JavaScript files with `vpx <file>`, for example `vpx ./scripts/seed.ts --dry-run`. It handles enums, decorators, JSX, and tsconfig `paths`, so do not add `tsx` or `ts-node` to run scripts. `vpx --watch <file>` reruns the file when a file it uses changes, in place of `tsx watch`. `vp node <file>` runs plain Node.js.

## Tool Versions

Run `vp toolchain` to show versions and relationships in the active Vite+
release. Add a tool name to select part of the graph. For example, run
`vp toolchain vite`. Use `--global` to ignore the local `vite-plus` package. Use
`vp why <package>` to show the package-manager dependency graph.

## Review Checklist

- [ ] Run `vp install` after pulling remote changes and before getting started.
- [ ] Run `vp check` and `vp test` to format, lint, type check and test changes.
- [ ] Check if there are `vite.config.ts` tasks or `package.json` scripts necessary for validation, run via `vp run <script>`.
- [ ] If setup, runtime, or package-manager behavior looks wrong, run `vp env doctor` and include its output when asking for help.

<!--VITE PLUS END-->
