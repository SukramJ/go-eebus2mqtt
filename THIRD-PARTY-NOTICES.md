# Third-party notices

go-eebus2mqtt is licensed under the MIT License (see [`LICENSE`](LICENSE)). Its
Go dependencies are listed in [`go.mod`](go.mod) and carry their own licences;
`make licenses` holds them to permissive ones. Files with portions of another
project name it in their copyright line;
[docs/provenance.md](docs/provenance.md) states the rules.

## Works with portions in this tree

### evcc — MIT

evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT
([text](licenses/evcc-MIT.txt)).

- Source: <https://github.com/evcc-io/evcc> at `f8b532c8a`, the packages
  `hems/eebus` and `server/eebus`.
- Portions: the states, timeouts and answers of the §14a state machine
  (`internal/cs`); the set-up of the eeBUS service, the statements to the control
  box and the grid connection point (`internal/eebus`); the set-up of the fake
  control box (`internal/eebus/eebustest`).

### eebus-go — MIT

eebus-go, Copyright 2022 Andreas Linde & Timo Vogel, Copyright 2023-2024 Andreas Linde, MIT
([text](licenses/eebus-go-MIT.txt)).

- Source: <https://github.com/enbility/eebus-go> at `v0.8.0`, `usecases/`.
- Portions: reading the limit and the measurements from the data of a feature
  (`internal/eebus/limitreader.go`, `internal/eebus/grid.go`); sending a limit
  from the control box's side (`internal/eebus/eebustest/box.go`).

### spine-go — MIT

spine-go, Copyright 2022 Andreas Linde & Timo Vogel, Copyright 2022-2025 Andreas Linde, MIT
([text](licenses/spine-go-MIT.txt)).

- Source: <https://github.com/SukramJ/spine-go> at `v0.8.0-sukramj.1`, a fork of
  <https://github.com/enbility/spine-go>: `spine/testdata` and
  `spine/nodemanagement_detaileddiscovery_test.go`.
- Portions: the three SPINE messages in `internal/eebus/testdata/spine` and the
  test that replays them (`internal/eebus/spinefix_test.go`).
