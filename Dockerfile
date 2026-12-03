FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/policy-proxy ./cmd/policy-proxy \
    && mkdir -p /out/state

FROM scratch
COPY --from=build /out/policy-proxy /policy-proxy
COPY --from=build --chown=65532:65532 /out/state /var/lib/policy
USER 65532:65532
EXPOSE 8080 8081 9090
ENTRYPOINT ["/policy-proxy"]
CMD ["-config", "/etc/policy/policy.yaml"]
