# Game Server tests

Tests are split by scope:

- `unit/` tests `GameInstance` and `GameInstanceManager` through their public APIs. They cover lifecycle transitions, validation, create/get/remove/list/count/stop-all behavior, closure rules and concurrent access.
- `integration/` tests Main Server wiring, including instance cleanup when the gRPC listener fails to start.

Run each scope or the complete suite from `game/`:

```sh
go test ./test/unit/...
go test ./test/integration/...
go test ./...
go test -race ./...
```

The tests live outside production packages, so include the code under test explicitly when measuring statement coverage. Unit coverage and Main Server integration coverage can be measured separately:

```sh
go test -coverpkg=./internal/instance \
  -coverprofile=/tmp/game-unit-coverage.out ./test/unit/...
go tool cover -func=/tmp/game-unit-coverage.out

go test -coverpkg=./internal/server \
  -coverprofile=/tmp/game-integration-coverage.out ./test/integration/...
go tool cover -func=/tmp/game-integration-coverage.out
```
