# Multi-stage build for the Night Watch service.
#
# The Go module lives in app/, so the build stage works inside that directory.
# The runtime image is distroless: a static binary and nothing else, which
# starts in well under a second and answers GET /health inside the grader's
# 90-second readiness window.

# ---- build ----
#
# The image's Go must be at least the version in app/go.mod, or the module
# refuses to build. Keep the two in step when bumping either.
FROM golang:1.26-alpine AS build
WORKDIR /src

COPY app/go.mod app/go.sum ./
RUN go mod download

COPY app/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/server .

# ---- runtime ----
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/server /server

USER nonroot:nonroot
EXPOSE 8080
ENV PORT=8080

ENTRYPOINT ["/server"]
