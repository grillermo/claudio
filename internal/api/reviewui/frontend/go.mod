// An empty module, so `go vet ./...` and `go test ./...` from the repo root skip this folder
// and never walk node_modules (some npm packages ship .go files).
module claudio/reviewui-frontend

go 1.27.5
