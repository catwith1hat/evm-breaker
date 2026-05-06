#!/usr/bin/env bash
# Build and run Probe against besu's bundled gnark JNI for empty-input
# G1MSM / G2MSM / Pairing precompile calls. See Probe.java header for
# context. Resolves the unverified surface in item #94.

set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
besu_libs="$here/../../vendor/besu/ethereum/evmtool/build/install/evmtool/lib"

if [[ ! -d "$besu_libs" ]]; then
    echo "$0: besu evmtool lib dir not found: $besu_libs" >&2
    echo "Build it first:  (cd ../../besu && ./gradlew :ethereum:evmtool:installDist)" >&2
    exit 1
fi

# Classpath: gnark JNI + besu-native-common (used by the JNI for log filtering)
# + JNA core. JNA's `jnidispatch` native is unpacked from jna-*.jar at runtime.
gnark_jar=$(ls "$besu_libs"/gnark-*.jar | head -1)
common_jar=$(ls "$besu_libs"/besu-native-common-*.jar | head -1)
jna_jar=$(ls "$besu_libs"/jna-[0-9]*.jar | head -1)
slf4j_api=$(ls "$besu_libs"/slf4j-api-*.jar | head -1)
slf4j_simple=$(ls "$besu_libs"/slf4j-simple-*.jar 2>/dev/null | head -1 || true)
[[ -z "$slf4j_simple" ]] && slf4j_simple=$(ls "$besu_libs"/log4j-slf4j*-impl-*.jar 2>/dev/null | head -1 || true)

cp="$gnark_jar:$common_jar:$jna_jar:$slf4j_api"
[[ -n "$slf4j_simple" ]] && cp="$cp:$slf4j_simple"

cd "$here"
javac -cp "$cp" Probe.java
java -cp ".:$cp" Probe
