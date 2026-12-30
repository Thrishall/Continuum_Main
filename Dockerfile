FROM golang:1.24-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/continuum ./cmd/server \
 && mkdir -p /out/state

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/continuum /app/continuum
COPY data/mock.json /app/data/mock.json
COPY --from=build --chown=nonroot:nonroot /out/state /app/state
ENV ADDR=0.0.0.0:8080 STATE_FILE=/app/state/state.json
VOLUME /app/state
EXPOSE 8080
HEALTHCHECK CMD ["/app/continuum", "-healthcheck"]
ENTRYPOINT ["/app/continuum"]
