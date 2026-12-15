#!/bin/bash

# Build the exporter and controller binaries for e2e tests
# This script ensures the binary is always up-to-date

set -e

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

BINARY_DIR="test/e2e/bin"

# Set the version information like release builds do, so tests can check it
VERSION_PKG="github.com/kuskoman/logstash-exporter/internal/config"
LDFLAGS="-X ${VERSION_PKG}.Version=e2e-test -X ${VERSION_PKG}.GitCommit=$(git rev-parse HEAD 2>/dev/null || echo unknown)"

mkdir -p "${BINARY_DIR}"

# build_binary <package> <binary name>
build_binary() {
    binary_path="${BINARY_DIR}/$2"
    echo -e "${YELLOW}Building $2...${NC}"
    if go build -ldflags="${LDFLAGS}" -o "${binary_path}" "$1"; then
        echo -e "${GREEN}✓ Binary built successfully: ${binary_path} ($(du -h "${binary_path}" | cut -f1))${NC}"
    else
        echo -e "${RED}✗ Failed to build ${binary_path}${NC}"
        exit 1
    fi
}

build_binary ./cmd/exporter logstash-exporter-e2e
build_binary ./cmd/controller logstash-exporter-controller-e2e
