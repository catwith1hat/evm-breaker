/// Run go-ethereum BLS12-381 test vectors through the bls12_381 crate
/// (ethrex's code path) and compare against expected outputs.
///
/// This catches any divergence between ethrex and the reference implementation.

use serde::Deserialize;
use std::fs;

#[derive(Deserialize)]
struct TestCase {
    #[serde(rename = "Input")]
    input: String,
    #[serde(rename = "Expected")]
    expected: String,
    #[serde(rename = "Name")]
    name: String,
}

const TESTS_DIR: &str =
    "../../vendor/go-ethereum/core/vm/testdata/precompiles";

// ───────────────────── BLS12-381 field modulus ─────────────────────
const BLS12_381_P: [u8; 48] = [
    0x1a, 0x01, 0x11, 0xea, 0x39, 0x7f, 0xe6, 0x9a, 0x4b, 0x1b, 0xa7, 0xb6,
    0x43, 0x4b, 0xac, 0xd7, 0x64, 0x77, 0x4b, 0x84, 0xf3, 0x85, 0x12, 0xbf,
    0x67, 0x30, 0xd2, 0xa0, 0xf6, 0xb0, 0xf6, 0x24, 0x1e, 0xab, 0xff, 0xfe,
    0xb1, 0x53, 0xff, 0xff, 0xb9, 0xfe, 0xff, 0xff, 0xff, 0xff, 0xaa, 0xab,
];

// ───────────── ethrex-style G1ADD (bls12_381 crate) ────────────────
fn ethrex_g1add(input: &[u8]) -> Result<Vec<u8>, String> {
    use bls12_381::{Fp, G1Affine, G1Projective};

    if input.len() != 256 {
        return Err(format!("invalid input length {}", input.len()));
    }

    fn parse_g1(data: &[u8]) -> Result<G1Projective, String> {
        if data[0..16] != [0u8; 16] { return Err("non-zero padding x".into()); }
        if data[64..80] != [0u8; 16] { return Err("non-zero padding y".into()); }
        let x_bytes: [u8; 48] = data[16..64].try_into().unwrap();
        let y_bytes: [u8; 48] = data[80..128].try_into().unwrap();

        let x = Fp::from_bytes(&x_bytes).into_option()
            .ok_or("x >= p")?;
        let y = Fp::from_bytes(&y_bytes).into_option()
            .ok_or("y >= p")?;

        if bool::from(x.is_zero()) && bool::from(y.is_zero()) {
            return Ok(G1Projective::identity());
        }

        let affine = G1Affine::new_unchecked(x, y);
        if !bool::from(affine.is_on_curve()) {
            return Err("not on curve".into());
        }
        Ok(G1Projective::from(affine))
    }

    let p1 = parse_g1(&input[0..128])?;
    let p2 = parse_g1(&input[128..256])?;

    let result = G1Affine::from(p1 + p2);
    let mut output = vec![0u8; 128];
    if !bool::from(result.is_identity()) {
        let unc = result.to_uncompressed();
        output[16..64].copy_from_slice(&unc[..48]);
        output[80..128].copy_from_slice(&unc[48..]);
    }
    Ok(output)
}

// ───────────── ethrex-style G1MSM (bls12_381 crate) ────────────────
fn ethrex_g1msm(input: &[u8]) -> Result<Vec<u8>, String> {
    use bls12_381::{Fp, G1Affine, G1Projective, Scalar};
    use ff::Field;

    if input.len() % 160 != 0 || input.is_empty() {
        return Err("invalid input length".into());
    }

    let mut result = G1Projective::identity();

    for chunk in input.chunks_exact(160) {
        // Parse point
        if chunk[0..16] != [0u8; 16] { return Err("non-zero padding x".into()); }
        if chunk[64..80] != [0u8; 16] { return Err("non-zero padding y".into()); }
        let x_bytes: [u8; 48] = chunk[16..64].try_into().unwrap();
        let y_bytes: [u8; 48] = chunk[80..128].try_into().unwrap();

        let x = Fp::from_bytes(&x_bytes).into_option().ok_or("x >= p")?;
        let y = Fp::from_bytes(&y_bytes).into_option().ok_or("y >= p")?;

        let point = if bool::from(x.is_zero()) && bool::from(y.is_zero()) {
            G1Projective::identity()
        } else {
            let affine = G1Affine::new_unchecked(x, y);
            if !bool::from(affine.is_on_curve()) {
                return Err("not on curve".into());
            }
            if !bool::from(affine.is_torsion_free()) {
                return Err("not in subgroup".into());
            }
            G1Projective::from(affine)
        };

        // Parse scalar
        let scalar_be = &chunk[128..160];
        let mut le = [0u8; 32];
        for (i, &b) in scalar_be.iter().rev().enumerate() {
            le[i] = b;
        }
        let limbs: [u64; 4] = [
            u64::from_le_bytes(le[0..8].try_into().unwrap()),
            u64::from_le_bytes(le[8..16].try_into().unwrap()),
            u64::from_le_bytes(le[16..24].try_into().unwrap()),
            u64::from_le_bytes(le[24..32].try_into().unwrap()),
        ];
        let scalar = Scalar::from_raw(limbs);

        if !bool::from(scalar.is_zero()) {
            result += point * scalar;
        }
    }

    let affine = G1Affine::from(result);
    let mut output = vec![0u8; 128];
    if !bool::from(affine.is_identity()) {
        let unc = affine.to_uncompressed();
        output[16..64].copy_from_slice(&unc[..48]);
        output[80..128].copy_from_slice(&unc[48..]);
    }
    Ok(output)
}

// ───────────── ethrex-style G2ADD (bls12_381 crate) ────────────────
fn ethrex_g2add(input: &[u8]) -> Result<Vec<u8>, String> {
    use bls12_381::{Fp, Fp2, G2Affine, G2Projective};

    if input.len() != 512 {
        return Err(format!("invalid input length {}", input.len()));
    }

    fn parse_g2(data: &[u8]) -> Result<G2Projective, String> {
        // EIP-2537 G2: x_c0(64) || x_c1(64) || y_c0(64) || y_c1(64) = 256 bytes
        if data[0..16] != [0u8; 16] { return Err("non-zero padding x0".into()); }
        if data[64..80] != [0u8; 16] { return Err("non-zero padding x1".into()); }
        if data[128..144] != [0u8; 16] { return Err("non-zero padding y0".into()); }
        if data[192..208] != [0u8; 16] { return Err("non-zero padding y1".into()); }

        let x0 = Fp::from_bytes(&<[u8;48]>::try_from(&data[16..64]).unwrap()).into_option().ok_or("x0 >= p")?;
        let x1 = Fp::from_bytes(&<[u8;48]>::try_from(&data[80..128]).unwrap()).into_option().ok_or("x1 >= p")?;
        let y0 = Fp::from_bytes(&<[u8;48]>::try_from(&data[144..192]).unwrap()).into_option().ok_or("y0 >= p")?;
        let y1 = Fp::from_bytes(&<[u8;48]>::try_from(&data[208..256]).unwrap()).into_option().ok_or("y1 >= p")?;

        if bool::from(x0.is_zero()) && bool::from(x1.is_zero())
            && bool::from(y0.is_zero()) && bool::from(y1.is_zero()) {
            return Ok(G2Projective::identity());
        }

        let affine = G2Affine::new_unchecked(
            Fp2 { c0: x0, c1: x1 },
            Fp2 { c0: y0, c1: y1 },
        );
        if !bool::from(affine.is_on_curve()) {
            return Err("not on curve".into());
        }
        Ok(G2Projective::from(affine))
    }

    let p1 = parse_g2(&input[0..256])?;
    let p2 = parse_g2(&input[256..512])?;

    let result = G2Affine::from(p1 + p2);
    let mut output = vec![0u8; 256];
    if !bool::from(result.is_identity()) {
        // bls12_381 to_uncompressed: x.c1 || x.c0 || y.c1 || y.c0
        let raw = result.to_uncompressed();
        output[16..64].copy_from_slice(&raw[48..96]);    // x_c0
        output[80..128].copy_from_slice(&raw[0..48]);    // x_c1
        output[144..192].copy_from_slice(&raw[144..192]); // y_c0
        output[208..256].copy_from_slice(&raw[96..144]);  // y_c1
    }
    Ok(output)
}

// ───────────── ethrex-style MAP_FP_TO_G1 ────────────────
fn ethrex_map_fp_to_g1(input: &[u8]) -> Result<Vec<u8>, String> {
    use bls12_381::{Fp, G1Affine, G1Projective, hash_to_curve::MapToCurve};

    if input.len() != 64 {
        return Err(format!("invalid input length {}", input.len()));
    }
    if input[0..16] != [0u8; 16] { return Err("non-zero padding".into()); }
    let fp = Fp::from_bytes(&<[u8;48]>::try_from(&input[16..64]).unwrap())
        .into_option().ok_or("fp >= p")?;

    let point = G1Projective::map_to_curve(&fp).clear_h();
    let affine = G1Affine::from(point);

    let mut output = vec![0u8; 128];
    if !bool::from(affine.is_identity()) {
        let unc = affine.to_uncompressed();
        output[16..64].copy_from_slice(&unc[..48]);
        output[80..128].copy_from_slice(&unc[48..]);
    }
    Ok(output)
}

// ───────────── ethrex-style MAP_FP2_TO_G2 ────────────────
const FP2_ZERO_MAPPED_TO_G2: [u8; 256] = {
    let mut out = [0u8; 256];
    // Hardcoded from ethrex precompiles.rs — the correct mapping for Fp2(0,0)
    let vals: [(usize, &[u8]); 4] = [
        (16, &[0x0a, 0x67, 0xd1, 0x2a, 0xcb, 0x3e, 0xba, 0x01, 0x5f, 0xe7, 0x6f, 0x16, 0x21, 0xa8, 0x09, 0x9c,
               0x06, 0x2a, 0xbd, 0xd5, 0x8e, 0x76, 0x7b, 0x23, 0xf3, 0x5e, 0x88, 0x93, 0x7e, 0x42, 0x15, 0x9e,
               0xd2, 0x59, 0x95, 0x65, 0xbc, 0xf6, 0x23, 0xf5, 0xc8, 0xd4, 0xce, 0x34, 0xd5, 0x67, 0xec, 0x25]),
        (80, &[0x18, 0xaa, 0x27, 0x1f, 0xee, 0x69, 0x9e, 0x10, 0xe1, 0x0a, 0xef, 0x6b, 0x06, 0xd5, 0x1a, 0x10,
               0x3e, 0x24, 0x1a, 0x52, 0xbe, 0x07, 0x43, 0x10, 0xcd, 0x75, 0x42, 0x63, 0xd6, 0xac, 0x96, 0xa2,
               0x43, 0x0a, 0x12, 0x81, 0x64, 0x48, 0x69, 0xf5, 0xab, 0x4e, 0x33, 0xe4, 0x25, 0xfb, 0x3c, 0x0e]),
        (144, &[0x05, 0xb6, 0x8a, 0xba, 0x34, 0x18, 0x94, 0xca, 0x6d, 0x5b, 0x5b, 0x34, 0x71, 0x0e, 0x38, 0x72,
                0xb8, 0x6b, 0xdc, 0xef, 0x1d, 0x5a, 0x2c, 0x5b, 0x33, 0xaf, 0x08, 0x67, 0xde, 0x2d, 0x48, 0x90,
                0x35, 0xfc, 0xb8, 0x27, 0x15, 0x67, 0x5b, 0x73, 0x50, 0x8f, 0xdb, 0xa6, 0x19, 0xbf, 0xfa, 0x0e]),
        (208, &[0x14, 0x41, 0xd5, 0x27, 0x78, 0xe6, 0x45, 0x2e, 0x1e, 0x68, 0xe2, 0x8c, 0xca, 0x8b, 0x37, 0x53,
                0xe2, 0xee, 0x3b, 0x8b, 0x3f, 0x1a, 0x0b, 0xbc, 0x5a, 0x84, 0xc3, 0xab, 0xf7, 0xfc, 0x67, 0x81,
                0xb0, 0xce, 0x73, 0x9f, 0x17, 0x70, 0x33, 0x0f, 0xdf, 0x78, 0x36, 0xa3, 0x6c, 0xf6, 0x6b, 0xfe]),
    ];
    // Can't copy_from_slice in const, so fill manually
    let mut i = 0;
    while i < 4 {
        let (off, bytes) = vals[i];
        let mut j = 0;
        while j < 48 {
            out[off + j] = bytes[j];
            j += 1;
        }
        i += 1;
    }
    out
};

fn ethrex_map_fp2_to_g2(input: &[u8]) -> Result<Vec<u8>, String> {
    use bls12_381::{Fp, Fp2, G2Affine, G2Projective, hash_to_curve::MapToCurve};

    if input.len() != 128 {
        return Err(format!("invalid input length {}", input.len()));
    }
    if input[0..16] != [0u8; 16] { return Err("non-zero padding c0".into()); }
    if input[64..80] != [0u8; 16] { return Err("non-zero padding c1".into()); }

    let c0 = Fp::from_bytes(&<[u8;48]>::try_from(&input[16..64]).unwrap())
        .into_option().ok_or("c0 >= p")?;
    let c1 = Fp::from_bytes(&<[u8;48]>::try_from(&input[80..128]).unwrap())
        .into_option().ok_or("c1 >= p")?;

    // Zero-input hardcoded result (matches ethrex)
    if bool::from(c0.is_zero()) && bool::from(c1.is_zero()) {
        return Ok(FP2_ZERO_MAPPED_TO_G2.to_vec());
    }

    let fp2 = Fp2 { c0, c1 };
    let point = G2Projective::map_to_curve(&fp2).clear_h();
    let affine = G2Affine::from(point);

    let mut output = vec![0u8; 256];
    if !bool::from(affine.is_identity()) {
        let raw = affine.to_uncompressed();
        output[16..64].copy_from_slice(&raw[48..96]);    // x_c0
        output[80..128].copy_from_slice(&raw[0..48]);    // x_c1
        output[144..192].copy_from_slice(&raw[144..192]); // y_c0
        output[208..256].copy_from_slice(&raw[96..144]);  // y_c1
    }
    Ok(output)
}

// ───────────── ethrex-style G2MSM ────────────────
fn ethrex_g2msm(input: &[u8]) -> Result<Vec<u8>, String> {
    use bls12_381::{Fp, Fp2, G2Affine, G2Projective, Scalar};
    use ff::Field;

    if input.len() % 288 != 0 || input.is_empty() {
        return Err("invalid input length".into());
    }

    let mut result = G2Projective::identity();

    for chunk in input.chunks_exact(288) {
        // Parse G2 point (256 bytes)
        if chunk[0..16] != [0u8; 16] { return Err("pad x0".into()); }
        if chunk[64..80] != [0u8; 16] { return Err("pad x1".into()); }
        if chunk[128..144] != [0u8; 16] { return Err("pad y0".into()); }
        if chunk[192..208] != [0u8; 16] { return Err("pad y1".into()); }

        let x0 = Fp::from_bytes(&<[u8;48]>::try_from(&chunk[16..64]).unwrap()).into_option().ok_or("x0>=p")?;
        let x1 = Fp::from_bytes(&<[u8;48]>::try_from(&chunk[80..128]).unwrap()).into_option().ok_or("x1>=p")?;
        let y0 = Fp::from_bytes(&<[u8;48]>::try_from(&chunk[144..192]).unwrap()).into_option().ok_or("y0>=p")?;
        let y1 = Fp::from_bytes(&<[u8;48]>::try_from(&chunk[208..256]).unwrap()).into_option().ok_or("y1>=p")?;

        let point = if bool::from(x0.is_zero()) && bool::from(x1.is_zero())
            && bool::from(y0.is_zero()) && bool::from(y1.is_zero()) {
            G2Projective::identity()
        } else {
            let affine = G2Affine::new_unchecked(
                Fp2 { c0: x0, c1: x1 },
                Fp2 { c0: y0, c1: y1 },
            );
            if !bool::from(affine.is_on_curve()) {
                return Err("not on curve".into());
            }
            if !bool::from(affine.is_torsion_free()) {
                return Err("not in subgroup".into());
            }
            G2Projective::from(affine)
        };

        // Parse scalar (32 bytes)
        let scalar_be = &chunk[256..288];
        let mut le = [0u8; 32];
        for (i, &b) in scalar_be.iter().rev().enumerate() {
            le[i] = b;
        }
        let limbs: [u64; 4] = [
            u64::from_le_bytes(le[0..8].try_into().unwrap()),
            u64::from_le_bytes(le[8..16].try_into().unwrap()),
            u64::from_le_bytes(le[16..24].try_into().unwrap()),
            u64::from_le_bytes(le[24..32].try_into().unwrap()),
        ];
        let scalar = Scalar::from_raw(limbs);

        if !bool::from(scalar.is_zero()) {
            result += G2Projective::from(point) * scalar;
        }
    }

    let affine = G2Affine::from(result);
    let mut output = vec![0u8; 256];
    if !bool::from(affine.is_identity()) {
        let raw = affine.to_uncompressed();
        output[16..64].copy_from_slice(&raw[48..96]);    // x_c0
        output[80..128].copy_from_slice(&raw[0..48]);    // x_c1
        output[144..192].copy_from_slice(&raw[144..192]); // y_c0
        output[208..256].copy_from_slice(&raw[96..144]);  // y_c1
    }
    Ok(output)
}

// ───────────── ethrex-style PAIRING ────────────────
fn ethrex_pairing(input: &[u8]) -> Result<Vec<u8>, String> {
    use bls12_381::{Fp, Fp2, G1Affine, G2Affine, G2Prepared, Gt, multi_miller_loop};

    if input.len() % 384 != 0 || input.is_empty() {
        return Err("invalid input length".into());
    }

    let mut points: Vec<(G1Affine, G2Prepared)> = Vec::new();

    for chunk in input.chunks_exact(384) {
        // G1 (128 bytes)
        if chunk[0..16] != [0u8; 16] { return Err("pad g1x".into()); }
        if chunk[64..80] != [0u8; 16] { return Err("pad g1y".into()); }
        let g1x = Fp::from_bytes(&<[u8;48]>::try_from(&chunk[16..64]).unwrap()).into_option().ok_or("g1x>=p")?;
        let g1y = Fp::from_bytes(&<[u8;48]>::try_from(&chunk[80..128]).unwrap()).into_option().ok_or("g1y>=p")?;

        let g1 = if bool::from(g1x.is_zero()) && bool::from(g1y.is_zero()) {
            G1Affine::identity()
        } else {
            let a = G1Affine::new_unchecked(g1x, g1y);
            if !bool::from(a.is_on_curve()) { return Err("g1 not on curve".into()); }
            if !bool::from(a.is_torsion_free()) { return Err("g1 not in subgroup".into()); }
            a
        };

        // G2 (256 bytes)
        if chunk[128..144] != [0u8; 16] { return Err("pad g2x0".into()); }
        if chunk[192..208] != [0u8; 16] { return Err("pad g2x1".into()); }
        if chunk[256..272] != [0u8; 16] { return Err("pad g2y0".into()); }
        if chunk[320..336] != [0u8; 16] { return Err("pad g2y1".into()); }

        let x0 = Fp::from_bytes(&<[u8;48]>::try_from(&chunk[144..192]).unwrap()).into_option().ok_or("g2x0>=p")?;
        let x1 = Fp::from_bytes(&<[u8;48]>::try_from(&chunk[208..256]).unwrap()).into_option().ok_or("g2x1>=p")?;
        let y0 = Fp::from_bytes(&<[u8;48]>::try_from(&chunk[272..320]).unwrap()).into_option().ok_or("g2y0>=p")?;
        let y1 = Fp::from_bytes(&<[u8;48]>::try_from(&chunk[336..384]).unwrap()).into_option().ok_or("g2y1>=p")?;

        let g2 = if bool::from(x0.is_zero()) && bool::from(x1.is_zero())
            && bool::from(y0.is_zero()) && bool::from(y1.is_zero()) {
            G2Affine::identity()
        } else {
            let a = G2Affine::new_unchecked(
                Fp2 { c0: x0, c1: x1 },
                Fp2 { c0: y0, c1: y1 },
            );
            if !bool::from(a.is_on_curve()) { return Err("g2 not on curve".into()); }
            if !bool::from(a.is_torsion_free()) { return Err("g2 not in subgroup".into()); }
            a
        };

        points.push((g1, G2Prepared::from(g2)));
    }

    let refs: Vec<(&G1Affine, &G2Prepared)> = points.iter().map(|(g1, g2)| (g1, g2)).collect();
    let result: Gt = multi_miller_loop(&refs).final_exponentiation();
    let is_one = result == Gt::identity();

    let mut output = vec![0u8; 32];
    if is_one { output[31] = 1; }
    Ok(output)
}

// ───────────────────── test runner ────────────────────
fn run_tests(file: &str, precompile_fn: fn(&[u8]) -> Result<Vec<u8>, String>) -> (usize, usize) {
    let path = format!("{}/{}", TESTS_DIR, file);
    let data = fs::read_to_string(&path).unwrap_or_else(|e| panic!("failed to read {path}: {e}"));
    let tests: Vec<TestCase> = serde_json::from_str(&data).unwrap();

    let mut pass = 0;
    let mut fail = 0;

    for test in &tests {
        let input = hex::decode(&test.input).unwrap();
        let expected = hex::decode(&test.expected).unwrap();

        match precompile_fn(&input) {
            Ok(output) => {
                if output == expected {
                    pass += 1;
                } else {
                    fail += 1;
                    println!("  MISMATCH: {}", test.name);
                    println!("    expected: {}", hex::encode(&expected));
                    println!("    got:      {}", hex::encode(&output));
                }
            }
            Err(e) => {
                fail += 1;
                println!("  ERROR: {} — {}", test.name, e);
            }
        }
    }

    (pass, fail)
}

fn run_fail_tests(file: &str, precompile_fn: fn(&[u8]) -> Result<Vec<u8>, String>) -> (usize, usize) {
    let path = format!("{}/{}", TESTS_DIR, file);
    let data = fs::read_to_string(&path).unwrap_or_else(|e| panic!("failed to read {path}: {e}"));

    #[derive(Deserialize)]
    struct FailCase {
        #[serde(rename = "Input")]
        input: String,
        #[serde(rename = "ExpectedError")]
        _expected_error: String,
        #[serde(rename = "Name")]
        name: String,
    }

    let tests: Vec<FailCase> = serde_json::from_str(&data).unwrap();

    let mut pass = 0;
    let mut fail = 0;

    for test in &tests {
        let input = hex::decode(&test.input).unwrap();
        match precompile_fn(&input) {
            Ok(output) => {
                fail += 1;
                println!("  SHOULD FAIL: {} — got success: {}", test.name, hex::encode(&output));
            }
            Err(_) => {
                pass += 1;
            }
        }
    }

    (pass, fail)
}

fn main() {
    println!("Running go-ethereum BLS12-381 test vectors through bls12_381 crate (ethrex path)\n");

    let suites: Vec<(&str, &str, fn(&[u8]) -> Result<Vec<u8>, String>)> = vec![
        ("blsG1Add.json", "fail-blsG1Add.json", ethrex_g1add),
        ("blsG1MultiExp.json", "fail-blsG1MultiExp.json", ethrex_g1msm),
        ("blsG2Add.json", "fail-blsG2Add.json", ethrex_g2add),
        ("blsG2MultiExp.json", "fail-blsG2MultiExp.json", ethrex_g2msm),
        ("blsMapG1.json", "fail-blsMapG1.json", ethrex_map_fp_to_g1),
        ("blsMapG2.json", "fail-blsMapG2.json", ethrex_map_fp2_to_g2),
        ("blsPairing.json", "fail-blsPairing.json", ethrex_pairing),
    ];

    let mut total_pass = 0;
    let mut total_fail = 0;

    for (success_file, fail_file, func) in &suites {
        println!("─── {} ───", success_file);
        let (p, f) = run_tests(success_file, *func);
        println!("  Success tests: {} pass, {} fail", p, f);
        total_pass += p;
        total_fail += f;

        println!("─── {} ───", fail_file);
        let (p, f) = run_fail_tests(fail_file, *func);
        println!("  Fail tests: {} pass (correctly rejected), {} fail (incorrectly accepted)", p, f);
        total_pass += p;
        total_fail += f;
    }

    println!("\n════════════════════════════════════════");
    println!("Total: {} pass, {} FAIL", total_pass, total_fail);
    if total_fail > 0 {
        println!("\n>>> DIVERGENCE DETECTED <<<");
    } else {
        println!("\nAll tests pass — no divergence found in BLS precompiles.");
    }
}
