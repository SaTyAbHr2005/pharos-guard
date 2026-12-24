# pharos-decision. Build it from the main folder:
#   docker build -f deploy/decision.Dockerfile -t pharos-decision .
FROM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
WORKDIR /src
COPY guard/go.mod guard/go.sum ./
RUN go mod download
COPY guard/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /pharos-decision ./cmd/pharos-decision

# Nothing else is in the image: no shell and no other program.
FROM scratch
COPY --from=build /pharos-decision /pharos-decision
USER 10001:10001
ENV PHAROS_DECISION_ADDRESS=0.0.0.0:47616
EXPOSE 47616
ENTRYPOINT ["/pharos-decision"]
