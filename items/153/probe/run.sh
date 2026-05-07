#!/usr/bin/env bash
# Build and run Probe against besu's bundled libsecp256k1 JNI shim. See
# Probe.java header for context. Resolves the open question for item #153:
# does besu's native ECRECOVER backend gate recId itself, or does it pass
# v ∈ {29, 30} → recId ∈ {2, 3} through to libsecp256k1_ecdsa_recover?

set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

# Resolve JARs from the gradle cache. besu pins these via gradle:
#   org.hyperledger.besu:secp256k1:1.5.0
#   org.hyperledger.besu:besu-native-common:1.5.0
#   net.java.dev.jna:jna:5.18.1
#   org.slf4j:slf4j-api (any reasonable version)
gradle_cache="$HOME/.gradle/caches/modules-2/files-2.1"

resolve_jar() {
    local pat="$1"
    local jar
    jar=$(find "$gradle_cache" -path "*$pat*" -name '*.jar' 2>/dev/null | head -1)
    if [[ -z "$jar" ]]; then
        echo "$0: could not find jar matching '$pat' under $gradle_cache" >&2
        echo "       run a besu gradle build first to populate the cache" >&2
        exit 1
    fi
    echo "$jar"
}

secp_jar=$(resolve_jar "org.hyperledger.besu/secp256k1/1.5.0")
common_jar=$(resolve_jar "org.hyperledger.besu/besu-native-common/1.5.0")
jna_jar=$(resolve_jar "net.java.dev.jna/jna/5")
slf4j_jar=$(resolve_jar "org.slf4j/slf4j-api/2")

cp="$secp_jar:$common_jar:$jna_jar:$slf4j_jar"

cd "$here"
javac -cp "$cp" Probe.java
java -cp ".:$cp" Probe
