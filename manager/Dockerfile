# Build CNPG's own PgBouncer supervisor in its upstream module. Its controller
# lives under internal/ and cannot be imported into the CNPG-I plugin.
FROM golang:1.26.12 AS build
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
ARG CNPG=github.com/cloudnative-pg/cloudnative-pg@v1.30.2
RUN go mod download -json "$CNPG" > /tmp/module.json && \
    grep -F '"Sum": "h1:l/7my8Oz98KxP/lXd0RHSfXLhaQH0avJeKiMIK151iM="' /tmp/module.json && \
    cp -R "$(go env GOMODCACHE)/$CNPG/." . && chmod -R u+w .
COPY sidecar.patch .
RUN git apply sidecar.patch && go build -trimpath -ldflags="-s -w" -o /manager ./cmd/manager

FROM ghcr.io/cloudnative-pg/pgbouncer:1.26.1-202611121015-trixie@sha256:6c91fd7383b8b098bc0c3b71dba4e98bd568c0d301b9fc66027fbc23259c6a7d
COPY --from=build /src/LICENSE /licenses/cloudnative-pg/LICENSE
COPY --from=build /manager /manager
ENTRYPOINT ["/manager", "pgbouncer", "run"]
