# Same Go release as the toolchain line in go.mod;
# .github/workflows/update-go.yml moves both to the newest patch release.
FROM golang:1.26.12-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /metricq-wizard .

FROM scratch
COPY --from=build /metricq-wizard /metricq-wizard
ENV WIZARD_DATA_DIR=/data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/metricq-wizard"]
