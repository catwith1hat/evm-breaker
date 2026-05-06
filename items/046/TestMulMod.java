// #46 — cross-check Besu UInt256.mulMod / addMod against java.math.BigInteger.
//
// Specifically targets the Knuth-divisor corner cases described in the worklog:
//   (1) quotient estimate = 2^64 - 1 on the first iteration (triggers
//       mulSubOverflow special path at UInt256.java:995)
//   (2) addBack recursion depth 2 (prior regression #10078 in besu)
//   (3) normalization shift = 0 (modulus already has MSB set)
//   (4) asymmetric operand widths (narrow * wide where product is 320-bit)
//   (5) modulus 2^256 - k for small k (Newton-Raphson reciprocal worst-case)
//   (6) sum crosses 2^256 with narrow modulus (ADDMOD 257-bit dividend path)
//
// A discrepancy against BigInteger.mod means Besu's UInt256 has a bug that
// other clients (which use their own independent impls) will not reproduce,
// yielding a consensus fork.

import java.math.BigInteger;
import java.util.Random;
import org.hyperledger.besu.evm.UInt256;

public class TestMulMod {
    static final BigInteger TWO_256 = BigInteger.ONE.shiftLeft(256);
    static final BigInteger MAX_U256 = TWO_256.subtract(BigInteger.ONE);

    static UInt256 u(BigInteger b) {
        byte[] raw = b.toByteArray();
        byte[] be = new byte[32];
        if (raw.length >= 32) {
            System.arraycopy(raw, raw.length - 32, be, 0, 32);
        } else {
            System.arraycopy(raw, 0, be, 32 - raw.length, raw.length);
        }
        // strip sign byte if present (BigInteger.toByteArray() two's complement)
        return UInt256.fromBytesBE(be);
    }

    static BigInteger bi(UInt256 x) {
        // toBigInteger returns unsigned positive
        return x.toBigInteger();
    }

    static int failures = 0;
    static int checks = 0;

    static void checkMulMod(BigInteger a, BigInteger b, BigInteger m, String tag) {
        checks++;
        if (m.signum() == 0) return;
        BigInteger truth = a.multiply(b).mod(m);
        BigInteger got = bi(u(a).mulMod(u(b), u(m)));
        if (!got.equals(truth)) {
            failures++;
            System.out.printf("  FAIL [%s] MULMOD%n    a = %s%n    b = %s%n    m = %s%n    truth = %s%n    besu  = %s%n",
                tag, a.toString(16), b.toString(16), m.toString(16), truth.toString(16), got.toString(16));
        }
    }

    static void checkAddMod(BigInteger a, BigInteger b, BigInteger m, String tag) {
        checks++;
        if (m.signum() == 0) return;
        BigInteger truth = a.add(b).mod(m);
        BigInteger got = bi(u(a).addMod(u(b), u(m)));
        if (!got.equals(truth)) {
            failures++;
            System.out.printf("  FAIL [%s] ADDMOD%n    a = %s%n    b = %s%n    m = %s%n    truth = %s%n    besu  = %s%n",
                tag, a.toString(16), b.toString(16), m.toString(16), truth.toString(16), got.toString(16));
        }
    }

    public static void main(String[] args) {
        System.out.println("Besu UInt256 mulMod / addMod cross-check against BigInteger\n");

        // ── (1) Quotient estimate = 2^64 - 1 on first iteration.
        // Arrange: upper 64 bits of the 512-bit product near 2^64 - 1, modulus
        // top limb = 2^63-1 so the first quotient digit is MAX - 1 or MAX.
        {
            BigInteger m = BigInteger.ONE.shiftLeft(255).add(BigInteger.ONE); // 2^255 + 1 (MSB set)
            BigInteger a = MAX_U256; // 2^256 - 1
            BigInteger b = MAX_U256;
            checkMulMod(a, b, m, "max*max mod (2^255+1)");
            // Variation with slight perturbations
            for (int k = 0; k < 16; k++) {
                BigInteger ak = a.subtract(BigInteger.valueOf(k));
                BigInteger bk = b.subtract(BigInteger.valueOf(k * 7L));
                checkMulMod(ak, bk, m, "edge1-k=" + k);
            }
        }

        // ── (2) addBack depth 2: construct inputs where 2-ULP correction happens.
        // Harder to construct explicitly; sweep around dense boundary values.
        {
            BigInteger m = BigInteger.ONE.shiftLeft(192); // 192-bit-ish modulus (1 in bit 192)
            for (int k = 0; k < 64; k++) {
                BigInteger a = MAX_U256.subtract(BigInteger.valueOf(k));
                BigInteger b = MAX_U256.subtract(BigInteger.valueOf(k * 11L));
                checkMulMod(a, b, m, "addBack-sweep-" + k);
            }
        }

        // ── (3) Normalization shift = 0 (modulus MSB already set).
        {
            for (int k = 1; k < 32; k++) {
                BigInteger m = BigInteger.ONE.shiftLeft(255).add(BigInteger.valueOf(k));
                BigInteger a = BigInteger.ONE.shiftLeft(255).subtract(BigInteger.valueOf(1));
                BigInteger b = BigInteger.ONE.shiftLeft(255).subtract(BigInteger.valueOf(k));
                checkMulMod(a, b, m, "norm-shift-0-" + k);
                checkAddMod(a, b, m, "norm-shift-0-add-" + k);
            }
        }

        // ── (4) Asymmetric width: 64-bit × 256-bit.
        {
            BigInteger m = MAX_U256.subtract(BigInteger.valueOf(7));
            BigInteger max64 = BigInteger.ONE.shiftLeft(64).subtract(BigInteger.ONE);
            for (int k = 0; k < 16; k++) {
                BigInteger a = max64.subtract(BigInteger.valueOf(k));
                BigInteger b = MAX_U256.subtract(BigInteger.valueOf(k * 17L));
                checkMulMod(a, b, m, "async-width-64x256-" + k);
            }
        }

        // ── (5) Modulus = 2^256 - k, small k (Newton-Raphson worst-case).
        {
            for (int k = 1; k < 32; k++) {
                BigInteger m = MAX_U256.subtract(BigInteger.valueOf(k - 1));
                BigInteger a = MAX_U256.subtract(BigInteger.valueOf(k));
                BigInteger b = MAX_U256.subtract(BigInteger.valueOf(k * 13L));
                checkMulMod(a, b, m, "max-minus-k-" + k);
            }
        }

        // ── (6) ADDMOD: sum crosses 2^256 with narrow modulus.
        {
            BigInteger max64 = BigInteger.ONE.shiftLeft(64).subtract(BigInteger.ONE);
            for (int k = 1; k < 32; k++) {
                BigInteger a = MAX_U256;
                BigInteger b = BigInteger.valueOf(k);
                BigInteger m64 = max64.subtract(BigInteger.valueOf(k));
                checkAddMod(a, b, m64, "sum-overflow-64-" + k);
                BigInteger m128 = BigInteger.ONE.shiftLeft(128).add(BigInteger.valueOf(k));
                checkAddMod(a, b, m128, "sum-overflow-128-" + k);
            }
            // Both operands = 2^256 - 1
            {
                BigInteger a = MAX_U256, b = MAX_U256;
                for (int k = 1; k < 16; k++) {
                    BigInteger m = BigInteger.ONE.shiftLeft(255).subtract(BigInteger.valueOf(k));
                    checkAddMod(a, b, m, "both-max-" + k);
                }
            }
            // m = 1 — result must always be 0
            for (int seed = 0; seed < 32; seed++) {
                Random r = new Random(seed);
                byte[] ab = new byte[32]; r.nextBytes(ab); ab[0] &= 0x7f;
                byte[] bb = new byte[32]; r.nextBytes(bb); bb[0] &= 0x7f;
                BigInteger a = new BigInteger(1, ab), b = new BigInteger(1, bb);
                checkAddMod(a, b, BigInteger.ONE, "m=1-" + seed);
                checkMulMod(a, b, BigInteger.ONE, "m=1-mul-" + seed);
            }
        }

        // ── (7) Random fuzz with biased dense inputs.
        {
            Random r = new Random(42);
            for (int i = 0; i < 2000; i++) {
                BigInteger a = new BigInteger(256, r);
                BigInteger b = new BigInteger(256, r);
                BigInteger m = new BigInteger(256, r).mod(MAX_U256.add(BigInteger.ONE));
                if (m.signum() == 0) m = BigInteger.ONE;
                checkMulMod(a, b, m, "random-" + i);
                checkAddMod(a, b, m, "random-add-" + i);
            }
        }

        System.out.printf("%nDone. Checks: %d. Failures: %d.%n", checks, failures);
        if (failures != 0) {
            System.exit(1);
        }
    }
}
