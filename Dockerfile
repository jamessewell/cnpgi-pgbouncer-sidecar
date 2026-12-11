FROM golang:1.26.12 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /plugin ./cmd/plugin

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /plugin /plugin
ENTRYPOINT ["/plugin"]
