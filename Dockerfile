FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod ./
COPY . .
# The release's version (the workflow passes it); RELEASE's when built by hand.
ARG VERSION=
RUN v="${VERSION:-$(cat RELEASE)}" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$v" -o /carbon-cost ./cmd/carbon-cost

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /carbon-cost /carbon-cost
ENV ADDR=:8090
EXPOSE 8090
ENTRYPOINT ["/carbon-cost"]
CMD ["serve"]
