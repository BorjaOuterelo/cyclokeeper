FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/cyclokeeper ./cmd/cyclokeeper \
    && mkdir /out/data

FROM scratch
COPY --from=build /out/cyclokeeper /cyclokeeper
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
ENV CYCLOKEEPER_DB=/data/cyclokeeper.db
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=60s --timeout=5s --start-period=10s CMD ["/cyclokeeper", "healthcheck"]
ENTRYPOINT ["/cyclokeeper"]
