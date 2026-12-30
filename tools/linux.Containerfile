FROM docker.io/library/golang:1.27.3-trixie

RUN apt-get update \
    && apt-get install -y --no-install-recommends git libgit2-dev pkg-config curl \
    && rm -rf /var/lib/apt/lists/*

ENV GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

CMD ["sh", "tools/check-linux.sh"]
