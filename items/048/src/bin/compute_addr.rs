// Compute the CREATE target address for sender=0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b nonce=0.
// Manual RLP encoding of [sender, 0] = 0xd6 || 0x94 || sender(20) || 0x80.

use alloy_primitives::{keccak256, Address};

fn main() {
    let sender: Address = "0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b".parse().unwrap();
    let mut rlp = Vec::with_capacity(23);
    rlp.push(0xd6); // list header: 0xc0 + 22
    rlp.push(0x94); // bytes header: 0x80 + 20
    rlp.extend_from_slice(sender.as_slice());
    rlp.push(0x80); // empty string = integer 0

    let h = keccak256(&rlp);
    let addr = &h[12..];
    println!("RLP = {}", hex::encode(&rlp));
    println!("CREATE target (nonce=0) = 0x{}", hex::encode(addr));
}
