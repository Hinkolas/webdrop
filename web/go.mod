// Sentinel module: marks web/ as a module boundary so Go tooling
// (go build/test/vet ./...) does not descend into node_modules, which can
// contain stray Go files. This directory is the bun/SvelteKit project; there
// is no Go code here.
module github.com/hinkolas/webdrop/web

go 1.25
