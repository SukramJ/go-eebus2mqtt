# SPDX-License-Identifier: MIT
FROM golang:1.27.5-alpine AS builder
COPY main.go /src/
RUN CGO_ENABLED=0 go build -o /supervisor /src/main.go

FROM scratch
COPY --from=builder /supervisor /
ENTRYPOINT ["/supervisor"]
