// Probe besu's secp256k1 JNI shim (LibSecp256k1JNI.ecrecover) directly.
//
// In-tree review of besu's ECRECPrecompiledContract.computeK1Native shows
// no explicit `recId in {0, 1}` gate before the JNI call:
//
//   final int recId = safeInput.get(63) - V_BASE;   // V_BASE = 27
//   LibSecp256k1JNI.ecrecover(messageHash, sigBytes, recId);
//
// The default (Bouncy Castle) path enforces recId in {0, 1} via
// SECPSignature.create. The actual native behavior is decided by the
// upstream besu-native-secp256k1 shim, which is delivered as a Maven
// JAR and is not present in the besu source tree. This probe answers
// the open question by calling the shim directly with a known-good
// signature and sweeping recId across in-range and out-of-range
// values — including v ∈ {29, 30}, which map to recId ∈ {2, 3} (the
// non-canonical branches that upstream libsecp256k1's
// secp256k1_ecdsa_recover is willing to recover for).
//
// The known-good signature (msg/r/s) is taken verbatim from besu's
// own ECRECPrecompiledContractTest parameter set: a v=0x1b (recId=0)
// vector that recovers to 0x0c65a9d9ffc02c7c99e36e32ce0f950c7804ceda.
// That gives us a baseline where recId=0 must succeed; if the JNI
// also returns success for recId=2 or 3 with a non-empty pubkey,
// besu-native diverges from besu-default (and from the other five
// clients) for the v ∈ {29, 30} ECRECOVER input.
//
// Build/run via run.sh.

import org.hyperledger.besu.nativelib.secp256k1.LibSecp256k1;
import org.hyperledger.besu.nativelib.secp256k1.LibSecp256k1JNI;
import org.hyperledger.besu.nativelib.secp256k1.LibSecp256k1JNI.ECRecoverResult;

import java.util.HexFormat;

public final class Probe {
    // Vector from
    // vendor/besu/evm/src/test/java/.../ECRECPrecompiledContractTest.java:49-50
    // Concatenation: hash (32 bytes) || v-word (32 bytes) || r (32 bytes) || s (32 bytes).
    // v-word last byte = 0x1b → recId = 0. Expected recovered address:
    //   0x0c65a9d9ffc02c7c99e36e32ce0f950c7804ceda
    private static final String HASH_HEX =
        "0049872459827432342344987245982743234234498724598274323423429943";
    private static final String R_HEX =
        "e8359c341771db7f9ea3a662a1741d27775ce277961470028e054ed3285aab8e";
    private static final String S_HEX =
        "31f63eaac35c4e6178abbc2a1073040ac9bbb0b67f2bc89a2e9593ba9abe8c53";
    private static final String EXPECTED_ADDR_HEX =
        "0c65a9d9ffc02c7c99e36e32ce0f950c7804ceda";

    public static void main(String[] args) {
        // Force-load the curve library first. libsecp256k1_ecrecover.so has
        // NEEDED=libsecp256k1.so.2, which gets satisfied by the already-loaded
        // libsecp256k1.so (SONAME=libsecp256k1.so.2) once it is dlopen'd into
        // the process. Touching LibSecp256k1.CONTEXT triggers that load.
        if (LibSecp256k1.CONTEXT == null) {
            System.err.println("LibSecp256k1.CONTEXT == null — curve lib failed to load");
            System.exit(2);
        }
        if (!LibSecp256k1JNI.ENABLED) {
            System.err.println("LibSecp256k1JNI.ENABLED == false — JNI failed to load");
            System.exit(2);
        }
        System.out.println("LibSecp256k1JNI loaded.");
        System.out.println("STATUS_SUCCESS = " + LibSecp256k1JNI.STATUS_SUCCESS
            + ", STATUS_FAIL = " + LibSecp256k1JNI.STATUS_FAIL
            + ", STATUS_ERROR = " + LibSecp256k1JNI.STATUS_ERROR);
        System.out.println();

        byte[] hash = HexFormat.of().parseHex(HASH_HEX);
        byte[] r = HexFormat.of().parseHex(R_HEX);
        byte[] s = HexFormat.of().parseHex(S_HEX);
        byte[] sig = new byte[64];
        System.arraycopy(r, 0, sig, 0, 32);
        System.arraycopy(s, 0, sig, 32, 32);

        // Sweep recId across:
        //   - canonical: 0, 1
        //   - non-canonical libsecp256k1 range: 2, 3
        //   - obviously out of range: 4, 5, 27, 100, 255, -1, -27, -128, Integer.MAX_VALUE,
        //     Integer.MIN_VALUE
        int[] recIds = {
            -128, -28, -27, -1, 0, 1, 2, 3, 4, 5, 27, 28, 100, 255,
            Integer.MAX_VALUE, Integer.MIN_VALUE
        };

        System.out.printf("%-12s %-8s %-9s %-66s %s%n",
            "recId", "status", "verdict", "publicKey/error", "address-from-pubkey");
        System.out.printf("%-12s %-8s %-9s %-66s %s%n",
            "------", "------", "-------", "---------------", "-------------------");

        for (int recId : recIds) {
            ECRecoverResult result = LibSecp256k1JNI.ecrecover(hash, sig, recId);
            String verdict;
            String detail;
            String addrLine = "";
            if (result.status() == 0 && result.publicKey().isPresent()) {
                verdict = "SUCCESS";
                byte[] pub = result.publicKey().get();
                detail = "0x" + HexFormat.of().formatHex(pub);
                // Same derivation besu does in ECRECPrecompiledContract.computeK1Native:
                //   keccak256(pub)[12..32]
                byte[] keccak = keccak256(pub);
                byte[] addr = new byte[20];
                System.arraycopy(keccak, 12, addr, 0, 20);
                String addrHex = HexFormat.of().formatHex(addr);
                addrLine = "0x" + addrHex;
                if (recId == 0 && !addrHex.equalsIgnoreCase(EXPECTED_ADDR_HEX)) {
                    addrLine += "  ← WARNING: expected 0x" + EXPECTED_ADDR_HEX;
                }
            } else if (result.error().isPresent()) {
                verdict = (result.status() == LibSecp256k1JNI.STATUS_FAIL) ? "FAIL" : "ERROR";
                detail = "\"" + result.error().get() + "\"";
            } else {
                verdict = (result.status() == LibSecp256k1JNI.STATUS_FAIL) ? "FAIL" : "ERROR";
                detail = "(no error string)";
            }
            System.out.printf("%-12d %-8d %-9s %-66s %s%n",
                recId, result.status(), verdict, detail, addrLine);
        }

        System.out.println();
        System.out.println("Interpretation:");
        System.out.println("  - recId=0 SUCCESS recovering 0x" + EXPECTED_ADDR_HEX
            + " → baseline confirmed.");
        System.out.println("  - If recId ∈ {2, 3} returns SUCCESS with a non-empty pubkey,");
        System.out.println("    besu's native ECRECOVER path diverges from besu-default and");
        System.out.println("    from the other five clients for v ∈ {29, 30} input.");
        System.out.println("  - If recId ∈ {2, 3} returns FAIL/ERROR, the JNI shim gates");
        System.out.println("    recId on its own and there is no consensus divergence — only");
        System.out.println("    a defensive-only missing guard in besu's Java code.");
    }

    // Minimal Keccak-256 for the address derivation. Uses the BouncyCastle
    // Keccak.Digest256 if available on the classpath via Tuweni's Hash, but to
    // avoid pulling in those JARs we ship a small standalone Keccak here.
    // Source-equivalent to FIPS 202 Keccak-f[1600] with rate=1088, capacity=512.
    private static byte[] keccak256(final byte[] input) {
        long[] state = new long[25];
        int rate = 136; // 1088 bits / 8

        int off = 0;
        int remaining = input.length;
        byte[] block = new byte[rate];
        while (remaining >= rate) {
            System.arraycopy(input, off, block, 0, rate);
            absorb(state, block, rate);
            keccakF1600(state);
            off += rate;
            remaining -= rate;
        }
        // pad: 0x01 || ... || 0x80 (Keccak, not SHA-3)
        byte[] last = new byte[rate];
        System.arraycopy(input, off, last, 0, remaining);
        last[remaining] = 0x01;
        last[rate - 1] |= (byte) 0x80;
        absorb(state, last, rate);
        keccakF1600(state);

        byte[] out = new byte[32];
        for (int i = 0; i < 32; i++) {
            out[i] = (byte) (state[i / 8] >>> (8 * (i % 8)));
        }
        return out;
    }

    private static void absorb(long[] state, byte[] block, int rate) {
        for (int i = 0; i < rate; i++) {
            state[i / 8] ^= ((long) (block[i] & 0xff)) << (8 * (i % 8));
        }
    }

    private static final long[] RC = {
        0x0000000000000001L, 0x0000000000008082L, 0x800000000000808AL, 0x8000000080008000L,
        0x000000000000808BL, 0x0000000080000001L, 0x8000000080008081L, 0x8000000000008009L,
        0x000000000000008AL, 0x0000000000000088L, 0x0000000080008009L, 0x000000008000000AL,
        0x000000008000808BL, 0x800000000000008BL, 0x8000000000008089L, 0x8000000000008003L,
        0x8000000000008002L, 0x8000000000000080L, 0x000000000000800AL, 0x800000008000000AL,
        0x8000000080008081L, 0x8000000000008080L, 0x0000000080000001L, 0x8000000080008008L
    };
    private static final int[] R = {
        0,  1, 62, 28, 27,
       36, 44,  6, 55, 20,
        3, 10, 43, 25, 39,
       41, 45, 15, 21,  8,
       18,  2, 61, 56, 14
    };

    private static void keccakF1600(long[] s) {
        long[] B = new long[25];
        long[] C = new long[5];
        long[] D = new long[5];
        for (int round = 0; round < 24; round++) {
            for (int x = 0; x < 5; x++) {
                C[x] = s[x] ^ s[x + 5] ^ s[x + 10] ^ s[x + 15] ^ s[x + 20];
            }
            for (int x = 0; x < 5; x++) {
                D[x] = C[(x + 4) % 5] ^ Long.rotateLeft(C[(x + 1) % 5], 1);
            }
            for (int i = 0; i < 25; i++) {
                s[i] ^= D[i % 5];
            }
            for (int x = 0; x < 5; x++) {
                for (int y = 0; y < 5; y++) {
                    int newX = y;
                    int newY = (2 * x + 3 * y) % 5;
                    B[newX + 5 * newY] = Long.rotateLeft(s[x + 5 * y], R[x + 5 * y]);
                }
            }
            for (int x = 0; x < 5; x++) {
                for (int y = 0; y < 5; y++) {
                    s[x + 5 * y] =
                        B[x + 5 * y] ^ ((~B[((x + 1) % 5) + 5 * y]) & B[((x + 2) % 5) + 5 * y]);
                }
            }
            s[0] ^= RC[round];
        }
    }
}
