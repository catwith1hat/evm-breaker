// #31 — cross-check Besu UInt256.add / sub / sar / shr / shl against
// java.math.BigInteger. The recommended follow-up from the meta-closure
// audit: the original ~25,000 differential checks (#32, #37, #41, #46,
// #47) covered ADDMOD/MULMOD/DIV/MOD/SDIV/SMOD only. Besu 26.5.0 added
// AddOperationV2, SubOperationV2, and routes SAR/SHR/SHL through the
// UInt256 record. These five new surfaces use simpler algorithms than
// the Knuth division chain but had not been differentially tested. This
// file extends the same pattern.
//
// EVM semantics (Yellow Paper):
//   ADD: (a + b) mod 2^256
//   SUB: (a - b) mod 2^256
//   SHL: shift ≥ 256 → 0; else (a << shift) mod 2^256
//   SHR: shift ≥ 256 → 0; else floor(a / 2^shift), unsigned
//   SAR: shift ≥ 256 → 0 if a positive (msb=0), MAX_U256 if a negative;
//        else floor(signed(a) / 2^shift), back to unsigned
//
// Besu API (UInt256.java):
//   value.add(other)        — line 462
//   value.sub(other)        — line 474
//   value.sar(shift)        — line 667; shift is a UInt256 (top-of-stack)
//   value.shr(shift)        — line 691
//   value.shl(shift)        — line 765
// All five accept and return UInt256.

import java.math.BigInteger;
import java.util.Random;
import org.hyperledger.besu.evm.UInt256;

public class TestAddSubShift {
    static final BigInteger TWO_256 = BigInteger.ONE.shiftLeft(256);
    static final BigInteger MAX_U256 = TWO_256.subtract(BigInteger.ONE);
    static final BigInteger TWO_255 = BigInteger.ONE.shiftLeft(255);
    static final BigInteger MIN_SIGNED = TWO_255;
    static final BigInteger NEG_ONE_256 = MAX_U256;

    static UInt256 u(BigInteger b) {
        byte[] raw = b.toByteArray();
        byte[] be = new byte[32];
        if (raw.length >= 32) {
            System.arraycopy(raw, raw.length - 32, be, 0, 32);
        } else {
            System.arraycopy(raw, 0, be, 32 - raw.length, raw.length);
        }
        return UInt256.fromBytesBE(be);
    }

    static BigInteger bi(UInt256 x) { return x.toBigInteger(); }

    // Convert a 256-bit unsigned value to signed interpretation for SAR.
    static BigInteger toSigned(BigInteger unsigned) {
        return unsigned.compareTo(TWO_255) >= 0 ? unsigned.subtract(TWO_256) : unsigned;
    }

    static BigInteger fromSigned(BigInteger signed) {
        return signed.signum() < 0 ? signed.add(TWO_256).mod(TWO_256) : signed.mod(TWO_256);
    }

    static int failures = 0;
    static int checks = 0;

    static void checkAdd(BigInteger a, BigInteger b, String tag) {
        checks++;
        BigInteger truth = a.add(b).mod(TWO_256);
        BigInteger got = bi(u(a).add(u(b)));
        if (!got.equals(truth)) {
            failures++;
            System.out.printf("  FAIL [%s] ADD%n    a = %s%n    b = %s%n    truth = %s%n    besu  = %s%n",
                tag, a.toString(16), b.toString(16), truth.toString(16), got.toString(16));
        }
    }

    static void checkSub(BigInteger a, BigInteger b, String tag) {
        checks++;
        BigInteger truth = a.subtract(b).mod(TWO_256);
        BigInteger got = bi(u(a).sub(u(b)));
        if (!got.equals(truth)) {
            failures++;
            System.out.printf("  FAIL [%s] SUB%n    a = %s%n    b = %s%n    truth = %s%n    besu  = %s%n",
                tag, a.toString(16), b.toString(16), truth.toString(16), got.toString(16));
        }
    }

    static BigInteger shlTruth(BigInteger a, BigInteger shift) {
        if (shift.compareTo(BigInteger.valueOf(256)) >= 0) return BigInteger.ZERO;
        int s = shift.intValueExact();
        return a.shiftLeft(s).mod(TWO_256);
    }

    static BigInteger shrTruth(BigInteger a, BigInteger shift) {
        if (shift.compareTo(BigInteger.valueOf(256)) >= 0) return BigInteger.ZERO;
        int s = shift.intValueExact();
        return a.shiftRight(s);  // a is unsigned (BigInteger ≥ 0), so logical shift
    }

    static BigInteger sarTruth(BigInteger a, BigInteger shift) {
        // EVM SAR with full 256-bit shift (or larger): fill with sign bit.
        BigInteger aS = toSigned(a);
        if (shift.compareTo(BigInteger.valueOf(256)) >= 0) {
            return aS.signum() < 0 ? MAX_U256 : BigInteger.ZERO;
        }
        int s = shift.intValueExact();
        BigInteger r = aS.shiftRight(s);  // arithmetic right shift on signed
        return fromSigned(r);
    }

    static void checkShl(BigInteger a, BigInteger shift, String tag) {
        checks++;
        BigInteger truth = shlTruth(a, shift);
        BigInteger got = bi(u(a).shl(u(shift)));
        if (!got.equals(truth)) {
            failures++;
            System.out.printf("  FAIL [%s] SHL%n    a = %s%n    shift = %s%n    truth = %s%n    besu  = %s%n",
                tag, a.toString(16), shift.toString(16), truth.toString(16), got.toString(16));
        }
    }

    static void checkShr(BigInteger a, BigInteger shift, String tag) {
        checks++;
        BigInteger truth = shrTruth(a, shift);
        BigInteger got = bi(u(a).shr(u(shift)));
        if (!got.equals(truth)) {
            failures++;
            System.out.printf("  FAIL [%s] SHR%n    a = %s%n    shift = %s%n    truth = %s%n    besu  = %s%n",
                tag, a.toString(16), shift.toString(16), truth.toString(16), got.toString(16));
        }
    }

    static void checkSar(BigInteger a, BigInteger shift, String tag) {
        checks++;
        BigInteger truth = sarTruth(a, shift);
        BigInteger got = bi(u(a).sar(u(shift)));
        if (!got.equals(truth)) {
            failures++;
            System.out.printf("  FAIL [%s] SAR%n    a = %s%n    shift = %s%n    truth = %s%n    besu  = %s%n",
                tag, a.toString(16), shift.toString(16), truth.toString(16), got.toString(16));
        }
    }

    public static void main(String[] args) {
        System.out.println("Besu UInt256 add/sub/sar/shr/shl cross-check against BigInteger\n");

        // ── (1) Trivial edges
        System.out.println("[1] trivial edges (0, 1, max, MIN_SIGNED, near boundaries)");
        BigInteger[] trivials = {
            BigInteger.ZERO,
            BigInteger.ONE,
            BigInteger.TWO,
            BigInteger.valueOf(0xFFFFFFFFL),                // u32 max
            BigInteger.ONE.shiftLeft(64),
            BigInteger.ONE.shiftLeft(64).subtract(BigInteger.ONE), // u64 max
            BigInteger.ONE.shiftLeft(127),
            BigInteger.ONE.shiftLeft(128).subtract(BigInteger.ONE), // u128 max
            BigInteger.ONE.shiftLeft(128),
            BigInteger.ONE.shiftLeft(192),
            TWO_255.subtract(BigInteger.ONE),               // signed_max
            TWO_255,                                        // MIN_SIGNED
            MAX_U256.subtract(BigInteger.ONE),
            MAX_U256,
        };
        for (BigInteger a : trivials) {
            for (BigInteger b : trivials) {
                checkAdd(a, b, "trivial");
                checkSub(a, b, "trivial");
            }
        }

        // ── (2) ADD wrap-around: x + (max - x) == max; max + 1 == 0
        System.out.println("[2] ADD wrap-around");
        for (BigInteger x : trivials) {
            checkAdd(MAX_U256, BigInteger.ONE, "max+1=0");
            checkAdd(MAX_U256.subtract(x), x.add(BigInteger.ONE).mod(TWO_256), "max+1 from x");
            checkAdd(x, MAX_U256.subtract(x), "complement");
            checkAdd(x, MAX_U256, "x+max");        // = x - 1 mod 2^256
            checkAdd(x, x, "x+x doubling");
        }

        // ── (3) SUB underflow: 0 - 1 == max; x - x == 0; x - max == x + 1
        System.out.println("[3] SUB underflow");
        for (BigInteger x : trivials) {
            checkSub(BigInteger.ZERO, x, "0-x");
            checkSub(x, BigInteger.ZERO, "x-0");
            checkSub(x, x, "x-x");
            checkSub(BigInteger.ZERO, BigInteger.ONE, "0-1=max");
            checkSub(x, MAX_U256, "x-max=x+1");
            checkSub(x, x.add(BigInteger.ONE).mod(TWO_256), "x-(x+1)=-1");
        }

        // ── (4) Carry/borrow propagation across all four limb boundaries
        System.out.println("[4] carry/borrow propagation across limb boundaries");
        BigInteger[] carryTriggers = {
            BigInteger.ONE.shiftLeft(64).subtract(BigInteger.ONE),     // u0 max → carry to u1
            BigInteger.ONE.shiftLeft(128).subtract(BigInteger.ONE),    // u1 max → carry to u2
            BigInteger.ONE.shiftLeft(192).subtract(BigInteger.ONE),    // u2 max → carry to u3
            MAX_U256,                                                  // u3 max → drop high bit
            // dense patterns near each limb boundary
            BigInteger.ONE.shiftLeft(64).subtract(BigInteger.TWO),
            BigInteger.ONE.shiftLeft(64),
            BigInteger.ONE.shiftLeft(64).add(BigInteger.ONE),
            BigInteger.ONE.shiftLeft(128).subtract(BigInteger.TWO),
            BigInteger.ONE.shiftLeft(128).add(BigInteger.ONE),
            BigInteger.ONE.shiftLeft(192).subtract(BigInteger.TWO),
            BigInteger.ONE.shiftLeft(192).add(BigInteger.ONE),
        };
        BigInteger[] adders = {
            BigInteger.ONE,
            BigInteger.TWO,
            BigInteger.ONE.shiftLeft(63),
            BigInteger.ONE.shiftLeft(64),
            BigInteger.ONE.shiftLeft(127),
            BigInteger.ONE.shiftLeft(128),
            BigInteger.ONE.shiftLeft(191),
            BigInteger.ONE.shiftLeft(192),
            BigInteger.ONE.shiftLeft(255),
        };
        for (BigInteger c : carryTriggers) {
            for (BigInteger d : adders) {
                checkAdd(c, d, "carry");
                checkAdd(d, c, "carry-rev");
                checkSub(c, d, "borrow");
                checkSub(d, c, "borrow-rev");
            }
        }

        // ── (5) SHL/SHR/SAR shift-amount sweep 0..256 with a few representative values
        System.out.println("[5] shift sweep 0..256 (each shift × 5 representative values)");
        BigInteger[] shiftValues = {
            MAX_U256,
            TWO_255,                                // sign bit only
            TWO_255.subtract(BigInteger.ONE),       // signed_max
            BigInteger.ONE,
            new BigInteger("DEADBEEFCAFEBABE0123456789ABCDEFFEDCBA98765432101234567890ABCDEF", 16),
        };
        for (int s = 0; s <= 256; s++) {
            BigInteger shift = BigInteger.valueOf(s);
            for (BigInteger x : shiftValues) {
                checkShl(x, shift, "shl s=" + s);
                checkShr(x, shift, "shr s=" + s);
                checkSar(x, shift, "sar s=" + s);
            }
        }

        // ── (6) Shift amounts ≥ 256 (large clamp) — must produce 0 (SHL/SHR) or fill (SAR)
        System.out.println("[6] shift ≥ 256 clamp (SHL/SHR → 0; SAR → 0/MAX by sign)");
        BigInteger[] bigShifts = {
            BigInteger.valueOf(256),
            BigInteger.valueOf(257),
            BigInteger.valueOf(1024),
            BigInteger.ONE.shiftLeft(63),
            BigInteger.ONE.shiftLeft(64),
            BigInteger.ONE.shiftLeft(128),
            BigInteger.ONE.shiftLeft(192),
            BigInteger.ONE.shiftLeft(255),
            MAX_U256,
        };
        BigInteger[] valuesForBigShift = {
            BigInteger.ZERO,
            BigInteger.ONE,
            MAX_U256,           // all bits set → SAR fills with MAX
            TWO_255,            // sign bit only → SAR fills with MAX
            TWO_255.subtract(BigInteger.ONE),
            BigInteger.valueOf(42),
        };
        for (BigInteger sh : bigShifts) {
            for (BigInteger x : valuesForBigShift) {
                checkShl(x, sh, "shl big");
                checkShr(x, sh, "shr big");
                checkSar(x, sh, "sar big");
            }
        }

        // ── (7) Random fuzz: 4000 ADD/SUB pairs, 4000 shift triplets
        System.out.println("[7] random fuzz (4000 add/sub pairs, 4000 shifts)");
        Random rng = new Random(0xC0FFEE12345678L);
        byte[] buf = new byte[32];
        for (int i = 0; i < 4000; i++) {
            rng.nextBytes(buf);
            BigInteger a = new BigInteger(1, buf);
            rng.nextBytes(buf);
            BigInteger b = new BigInteger(1, buf);
            checkAdd(a, b, "fuzz");
            checkSub(a, b, "fuzz");
        }
        for (int i = 0; i < 4000; i++) {
            rng.nextBytes(buf);
            BigInteger a = new BigInteger(1, buf);
            // Bias shifts: 50% in [0, 256), 25% near 256, 25% full random.
            BigInteger shift;
            int kind = rng.nextInt(4);
            if (kind == 0) shift = BigInteger.valueOf(rng.nextInt(256));
            else if (kind == 1) shift = BigInteger.valueOf(250 + rng.nextInt(20));
            else { rng.nextBytes(buf); shift = new BigInteger(1, buf); }
            checkShl(a, shift, "fuzz");
            checkShr(a, shift, "fuzz");
            checkSar(a, shift, "fuzz");
        }

        // ── (8) Algebraic identities
        System.out.println("[8] algebraic identities");
        for (BigInteger x : trivials) {
            // (x + y) - y == x for randomised y
            BigInteger y = MAX_U256.divide(BigInteger.TWO).add(BigInteger.valueOf(7)).mod(TWO_256);
            BigInteger sum = bi(u(x).add(u(y)));
            BigInteger back = bi(UInt256.fromBytesBE(toBE(sum)).sub(u(y)));
            checks++;
            if (!back.equals(x)) {
                failures++;
                System.out.printf("  FAIL [identity] (x+y)-y%n    x = %s%n    y = %s%n    got = %s%n",
                    x.toString(16), y.toString(16), back.toString(16));
            }
            // SHL by k then SHR by k retains low (256-k) bits → equals x & ((1<<(256-k))-1)
            for (int k = 1; k < 256; k += 17) {
                BigInteger sh = BigInteger.valueOf(k);
                BigInteger lo = bi(u(x).shl(u(sh)).shr(u(sh)));
                BigInteger expect = x.mod(BigInteger.ONE.shiftLeft(256 - k));
                checks++;
                if (!lo.equals(expect)) {
                    failures++;
                    System.out.printf("  FAIL [identity] (x<<%d)>>%d%n    x = %s%n    expect = %s%n    got = %s%n",
                        k, k, x.toString(16), expect.toString(16), lo.toString(16));
                }
            }
        }

        System.out.printf("%nDone. Checks: %d  Failures: %d%n", checks, failures);
        if (failures != 0) System.exit(1);
    }

    static byte[] toBE(BigInteger b) {
        byte[] raw = b.toByteArray();
        byte[] be = new byte[32];
        if (raw.length >= 32) System.arraycopy(raw, raw.length - 32, be, 0, 32);
        else System.arraycopy(raw, 0, be, 32 - raw.length, raw.length);
        return be;
    }
}
