# Image of the ryde-service API. Build and run it with docker compose (see README "Run in Docker").
# Two stages: the Go toolchain compiles a static binary; the runtime image holds only that binary.

FROM golang:1.27.4-alpine AS build
WORKDIR /src
# Dependencies first, so code changes do not download them again.
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ryde-service ./cmd/ryde-service \
    && mkdir -p /out/data/profile-photos

# Distroless: no shell or package manager; ships CA certificates for the Google and Midtrans calls.
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/ryde-service /app/ryde-service
# The photo directory belongs to the nonroot user (65532). A new named volume mounted here takes
# over this owner, so the service can write photos without running as root.
COPY --from=build --chown=65532:65532 /out/data /var/lib
ENV PROFILE_PHOTO_DIR=/var/lib/profile-photos
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/app/ryde-service"]
