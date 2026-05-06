// Probe besu's BLS12-381 JNI (LibGnarkEIP2537) with empty input for the
// three precompiles where besu's wrapper omits a length pre-check:
//   G1MSM (0x0c), G2MSM (0x0e), Pairing (0x0f).
//
// The five other audited clients (revm, geth, erigon, nethermind, ethrex)
// reject empty input at the wrapper before reaching the underlying library.
// Besu defers entirely to LibGnarkEIP2537.eip2537_perform_operation, so this
// probe records the raw JNI behavior and resolves item #94.
//
// Build/run via run.sh (handles classpath and the JNA `jnidispatch` native
// extraction).

import com.sun.jna.ptr.IntByReference;
import org.hyperledger.besu.nativelib.gnark.LibGnarkEIP2537;

import java.util.HexFormat;

public final class Probe {
    public static void main(String[] args) {
        if (!LibGnarkEIP2537.ENABLED) {
            System.err.println("LibGnarkEIP2537.ENABLED == false — JNI failed to load");
            System.exit(2);
        }
        probe("G1MSM   (precompile 0x0c, pair length 160)",
              LibGnarkEIP2537.BLS12_G1MULTIEXP_OPERATION_SHIM_VALUE);
        probe("G2MSM   (precompile 0x0e, pair length 288)",
              LibGnarkEIP2537.BLS12_G2MULTIEXP_OPERATION_SHIM_VALUE);
        probe("Pairing (precompile 0x0f, pair length 384)",
              LibGnarkEIP2537.BLS12_PAIR_OPERATION_SHIM_VALUE);
    }

    private static void probe(String label, byte operationId) {
        byte[] input = new byte[0];
        byte[] result = new byte[LibGnarkEIP2537.EIP2537_PREALLOCATE_FOR_RESULT_BYTES];
        byte[] error = new byte[LibGnarkEIP2537.EIP2537_PREALLOCATE_FOR_ERROR_BYTES];
        IntByReference oLen = new IntByReference(
                LibGnarkEIP2537.EIP2537_PREALLOCATE_FOR_RESULT_BYTES);
        IntByReference errLen = new IntByReference(
                LibGnarkEIP2537.EIP2537_PREALLOCATE_FOR_ERROR_BYTES);

        int errorNo = LibGnarkEIP2537.eip2537_perform_operation(
                operationId, input, input.length, result, oLen, error, errLen);

        System.out.println(label);
        System.out.println("  operationId = " + operationId);
        System.out.println("  errorNo     = " + errorNo);
        System.out.println("  outputLen   = " + oLen.getValue());
        System.out.println("  errorLen    = " + errLen.getValue());
        if (errorNo == 0) {
            int n = oLen.getValue();
            byte[] outBytes = new byte[n];
            System.arraycopy(result, 0, outBytes, 0, n);
            String preview = (n == 0) ? "(empty)" : "0x" + HexFormat.of().formatHex(outBytes);
            System.out.println("  output      = " + preview);
            System.out.println("  verdict     = SUCCESS — diverges from 5 strict clients");
        } else {
            int n = errLen.getValue();
            byte[] errBytes = new byte[n];
            System.arraycopy(error, 0, errBytes, 0, n);
            System.out.println("  errorString = " + new String(errBytes).trim());
            System.out.println("  verdict     = ERROR — agrees with 5 strict clients");
        }
        System.out.println();
    }
}
