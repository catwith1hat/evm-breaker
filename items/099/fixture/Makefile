GETH_DIR := ../../go-ethereum
FIXTURE_DIR := $(shell pwd)

.PHONY: all predicate-revm predicate-geth evm-run clean

all: predicate-revm predicate-geth evm-run

# Direct predicate check: revm AccountInfo::is_empty() with code_hash=0
predicate-revm:
	@echo "=== revm predicate check ==="
	cargo run --manifest-path $(FIXTURE_DIR)/Cargo.toml --bin predicate_check

# Direct predicate check: geth stateObject.empty() with codeHash=0
predicate-geth:
	@echo "=== geth predicate check ==="
	cd $(GETH_DIR) && go run $(FIXTURE_DIR)/predicate_check_geth.go

# Full EVM state-transition: SENDER→CALLER→CALL(TARGET,0) under SpuriousDragon
# Uses custom DB wrapper to preserve code_hash=0 (InMemoryDB normalises to KECCAK_EMPTY)
evm-run:
	@echo "=== full EVM run (revm) ==="
	cargo run --manifest-path $(FIXTURE_DIR)/Cargo.toml --bin evm_run

clean:
	cargo clean --manifest-path $(FIXTURE_DIR)/Cargo.toml
