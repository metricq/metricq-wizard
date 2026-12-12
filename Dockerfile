FROM golang:1.26-alpine AS build
WORKDIR /src
COPY metricq-go /metricq-go
COPY metricq-wizard/go.mod metricq-wizard/go.sum ./
RUN go mod download
COPY metricq-wizard/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /metricq-wizard .

FROM scratch
COPY --from=build /metricq-wizard /metricq-wizard
ENV WIZARD_DATA_DIR=/data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/metricq-wizard"]
