/// Verify that the G1MSM precompile (0x0d) with a crafted input produces
/// different results between ethrex (bls12_381 crate) and reth/others (blst).
///
/// The crafted input has a G1 point whose x-coordinate starts with 0x40,
/// which the bls12_381 crate's from_uncompressed interprets as the "infinity"
/// flag, returning the identity point. Other clients reject this as an invalid
/// field element (>= p).

use blst::*;

fn main() {
    // Construct G1MSM input: 1 pair of (G1 point, scalar)
    // Total: 160 bytes = 128 (point) + 32 (scalar)

    // G1 point: x has 0x40 in MSB (after 16-byte zero padding)
    let mut input = vec![0u8; 160];
    // x: 16 zero padding + 48-byte coordinate starting with 0x40
    input[16] = 0x40; // This is the first byte of the 48-byte x-coordinate
    // y: 16 zero padding + 48 zero bytes (already zero)
    // scalar: 1 (nonzero)
    input[159] = 1; // Last byte of 32-byte scalar = 1

    println!("G1MSM input (hex): {}", hex::encode(&input));
    println!("Input length: {} bytes", input.len());
    println!();

    // --- Simulate ethrex's behavior ---
    println!("=== ethrex (bls12_381 crate) behavior ===");
    let ethrex_result = simulate_ethrex_g1msm(&input);
    match &ethrex_result {
        Ok(output) => println!("  SUCCESS: {}", hex::encode(output)),
        Err(e) => println!("  ERROR: {}", e),
    }

    // --- Simulate reth/blst behavior ---
    println!("\n=== reth/blst behavior ===");
    let blst_result = simulate_blst_g1msm(&input);
    match &blst_result {
        Ok(output) => println!("  SUCCESS: {}", hex::encode(output)),
        Err(e) => println!("  ERROR: {}", e),
    }

    println!();
    match (&ethrex_result, &blst_result) {
        (Ok(_), Err(_)) => println!("*** FORK: ethrex succeeds, reth/blst fails ***"),
        (Err(_), Ok(_)) => println!("*** FORK: ethrex fails, reth/blst succeeds ***"),
        (Ok(a), Ok(b)) if a != b => println!("*** FORK: both succeed but different outputs ***"),
        _ => println!("No fork (same behavior)"),
    }
}

fn simulate_ethrex_g1msm(input: &[u8]) -> Result<Vec<u8>, String> {
    use bls12_381::{G1Affine, G1Projective, Scalar};
    use bls12_381::hash_to_curve::MapToCurve;

    if input.len() != 160 {
        return Err("Invalid input length".into());
    }

    // Parse G1 point (128 bytes)
    let point_bytes = &input[0..128];

    // parse_coordinate for x
    if point_bytes[0..16] != [0u8; 16] {
        return Err("Non-zero padding in x".into());
    }
    let x_bytes: [u8; 48] = point_bytes[16..64].try_into().unwrap();

    // parse_coordinate for y
    if point_bytes[64..80] != [0u8; 16] {
        return Err("Non-zero padding in y".into());
    }
    let y_bytes: [u8; 48] = point_bytes[80..128].try_into().unwrap();

    // ethrex's parse_g1_point (bls12_381 version, line 1976)
    let all_zero = [0u8; 48];
    let g1_point = if x_bytes == all_zero && y_bytes == all_zero {
        G1Projective::identity()
    } else {
        // Concatenate into 96-byte array for from_uncompressed
        let mut g1_bytes = [0u8; 96];
        g1_bytes[0..48].copy_from_slice(&x_bytes);
        g1_bytes[48..96].copy_from_slice(&y_bytes);

        let g1_affine: Option<G1Affine> = G1Affine::from_uncompressed(&g1_bytes).into();
        match g1_affine {
            Some(a) => G1Projective::from(a),
            None => return Err("Invalid G1 point (from_uncompressed failed)".into()),
        }
    };

    // Parse scalar (32 bytes)
    let scalar_bytes = &input[128..160];
    // ethrex uses Scalar::from_raw which does Montgomery reduction
    let mut scalar_le = [0u64; 4];
    for (i, chunk) in scalar_bytes.chunks(8).rev().enumerate() {
        if i < 4 {
            let mut buf = [0u8; 8];
            let start = 8 - chunk.len();
            buf[start..].copy_from_slice(chunk);
            scalar_le[i] = u64::from_be_bytes(buf);
        }
    }
    // Actually, simpler: convert BE bytes to LE u64 limbs
    let mut le_bytes = [0u8; 32];
    for (i, b) in scalar_bytes.iter().rev().enumerate() {
        le_bytes[i] = *b;
    }
    scalar_le[0] = u64::from_le_bytes(le_bytes[0..8].try_into().unwrap());
    scalar_le[1] = u64::from_le_bytes(le_bytes[8..16].try_into().unwrap());
    scalar_le[2] = u64::from_le_bytes(le_bytes[16..24].try_into().unwrap());
    scalar_le[3] = u64::from_le_bytes(le_bytes[24..32].try_into().unwrap());

    let scalar = Scalar::from_raw(scalar_le);

    // Compute MSM: scalar * point
    let result = g1_point * scalar;

    // Encode result
    if bool::from(result.is_identity()) {
        return Ok(vec![0u8; 128]);
    }
    let affine = G1Affine::from(result);
    let bytes = affine.to_uncompressed();
    let mut out = Vec::with_capacity(128);
    out.extend_from_slice(&[0u8; 16]);
    out.extend_from_slice(&bytes[0..48]);
    out.extend_from_slice(&[0u8; 16]);
    out.extend_from_slice(&bytes[48..96]);
    Ok(out)
}

fn simulate_blst_g1msm(input: &[u8]) -> Result<Vec<u8>, String> {
    if input.len() != 160 {
        return Err("Invalid input length".into());
    }

    // reth's read_g1_point: parse 128-byte G1 point
    let point_bytes = &input[0..128];

    // Check padding
    if point_bytes[0..16] != [0u8; 16] {
        return Err("Non-zero padding in x".into());
    }
    if point_bytes[64..80] != [0u8; 16] {
        return Err("Non-zero padding in y".into());
    }

    // reth's approach: use blst_p1_deserialize or manual construction
    // Let me replicate what reth does
    unsafe {
        let mut affine = blst_p1_affine::default();

        // Check if all zeros (infinity)
        let is_inf = point_bytes.iter().all(|&b| b == 0);
        if is_inf {
            // Return identity
            return Ok(vec![0u8; 128]);
        }

        // Parse x coordinate
        let x_bytes = &point_bytes[16..64]; // 48 bytes
        let y_bytes = &point_bytes[80..128]; // 48 bytes

        blst_fp_from_bendian(&mut affine.x, x_bytes.as_ptr());
        blst_fp_from_bendian(&mut affine.y, y_bytes.as_ptr());

        // reth checks: on curve and in subgroup
        if !blst_p1_affine_on_curve(&affine) {
            return Err("Point not on curve".into());
        }
        if !blst_p1_affine_in_g1(&affine) {
            return Err("Point not in G1 subgroup".into());
        }

        // Parse scalar
        let scalar_bytes = &input[128..160];

        // Compute scalar * point
        let mut p = blst_p1::default();
        blst_p1_from_affine(&mut p, &affine);

        let mut result = blst_p1::default();
        blst_p1_mult(&mut result, &p, scalar_bytes.as_ptr(), 256);

        let mut result_affine = blst_p1_affine::default();
        blst_p1_to_affine(&mut result_affine, &result);

        if blst_p1_affine_is_inf(&result_affine) {
            return Ok(vec![0u8; 128]);
        }

        let mut out = Vec::with_capacity(128);
        let mut x_out = [0u8; 48];
        let mut y_out = [0u8; 48];
        blst_bendian_from_fp(&mut x_out as *mut u8, &result_affine.x);
        blst_bendian_from_fp(&mut y_out as *mut u8, &result_affine.y);
        out.extend_from_slice(&[0u8; 16]);
        out.extend_from_slice(&x_out);
        out.extend_from_slice(&[0u8; 16]);
        out.extend_from_slice(&y_out);
        Ok(out)
    }
}
