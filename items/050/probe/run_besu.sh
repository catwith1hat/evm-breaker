#!/usr/bin/env bash
# run_besu.sh — compile BesuVerify.java against besu's Blake2bfMessageDigest
# and Bouncy Castle from the gradle cache, then run it against vectors.bin.

set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
gradle_cache="$HOME/.gradle/caches/modules-2/files-2.1"

resolve_jar() {
    local pat="$1"
    local jar
    jar=$(find "$gradle_cache" -path "*$pat*" -name '*.jar' 2>/dev/null | head -1)
    if [[ -z "$jar" ]]; then
        echo "$0: could not find jar matching '$pat'" >&2
        exit 1
    fi
    echo "$jar"
}

bcprov=$(resolve_jar "org.bouncycastle/bcprov-jdk18on/1.83")
blake2bf=$(resolve_jar "org.hyperledger.besu/blake2bf/1.5.0")
slf4j=$(resolve_jar "org.slf4j/slf4j-api/2")
jna=$(resolve_jar "net.java.dev.jna/jna/5")

# Source the besu Blake2bfMessageDigest directly to avoid a circular jar
# dependency — besu's evm jar isn't on the cache by default. The class
# only depends on bcprov, the blake2bf JNI jar, and slf4j.
besu_src="$here/../../../vendor/besu/crypto/algorithms/src/main/java"

cd "$here"
mkdir -p classes
javac -cp "$bcprov:$blake2bf:$slf4j:$jna" \
    -d classes \
    "$besu_src/org/hyperledger/besu/crypto/Blake2bfMessageDigest.java" \
    BesuVerify.java

java -cp "classes:$bcprov:$blake2bf:$slf4j:$jna" BesuVerify vectors.bin
