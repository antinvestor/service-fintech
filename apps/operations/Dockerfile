# ---------- Builder ----------
FROM --platform=$BUILDPLATFORM golang:1.27@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /app

ARG REPOSITORY
ARG VERSION=dev
ARG REVISION=none
ARG BUILDTIME

COPY go.mod go.sum ./
RUN go mod download

COPY ./apps/operations ./apps/operations
COPY ./apps/funding ./apps/funding
COPY ./pkg ./pkg
COPY ./products/operations/workflows ./products/operations/workflows

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
	go build -trimpath \
	-ldflags="-s -w \
	-X github.com/pitabwire/frame/version.Repository=${REPOSITORY} \
	-X github.com/pitabwire/frame/version.Version=${VERSION} \
	-X github.com/pitabwire/frame/version.Commit=${REVISION} \
	-X github.com/pitabwire/frame/version.Date=${BUILDTIME}" \
	-o /app/binary ./apps/operations/cmd/

# ---------- Final ----------
FROM cgr.dev/chainguard/static:latest@sha256:207a5673ab31ed83332e54ae33d0f1de4adb5984bd93b8309789889e7bf30ba6
USER 65532:65532
WORKDIR /
COPY --from=builder /app/binary /service
COPY --from=builder /app/apps/operations/migrations /migrations
COPY --from=builder /app/products/operations/workflows /workflows
ENV MIGRATION_PATH=/migrations
ENTRYPOINT ["/service"]
