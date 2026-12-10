FROM golang:1.26-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=${VERSION}" -o /app/bin/bulk-loagen .

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /app/bin/bulk-loagen /bulk-loagen

EXPOSE 8080
ENTRYPOINT ["/bulk-loagen"]
