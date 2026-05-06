FIXTURE_DIR := $(shell pwd)

.PHONY: all go rust python clean

all: python go rust

# Build canonical and malformed log files + print analysis
python:
	@echo "=== log construction ==="
	python3 $(FIXTURE_DIR)/make_logs.py

# Test geth and erigon logic (no external imports, self-contained Go)
go:
	@echo "=== geth + erigon (Go) ==="
	go run $(FIXTURE_DIR)/erigon_check.go

# Test ethrex logic (self-contained Rust, no ethrex dependency needed)
rust:
	@echo "=== ethrex (Rust) ==="
	cargo run --manifest-path $(FIXTURE_DIR)/Cargo.toml --bin ethrex_check

clean:
	rm -f canonical_log.bin malformed_log.bin
	cargo clean --manifest-path $(FIXTURE_DIR)/Cargo.toml
