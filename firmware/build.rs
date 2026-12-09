//! Build script: runs on the host before the firmware compiles.
//!
//! It copies `memory.x` where the linker will find it and tells the linker
//! which linker scripts to use. Without this the build "succeeds" but the
//! binary has no vector table or memory layout and won't boot.

use std::env;
use std::fs;
use std::path::PathBuf;

fn main() {
    // Copy memory.x into OUT_DIR and add OUT_DIR to the linker search path.
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
    fs::write(out.join("memory.x"), include_bytes!("memory.x")).unwrap();
    println!("cargo:rustc-link-search={}", out.display());

    // Only rerun this script when memory.x changes.
    println!("cargo:rerun-if-changed=memory.x");

    // Don't page-align sections (flash and RAM addresses aren't page-aligned).
    println!("cargo:rustc-link-arg-bins=--nmagic");
    // cortex-m-rt: vector table, reset handler, section layout (uses memory.x).
    println!("cargo:rustc-link-arg-bins=-Tlink.x");
    // embassy-rp: puts the BOOT2 bootloader in the BOOT2 region.
    println!("cargo:rustc-link-arg-bins=-Tlink-rp.x");
    // defmt: keeps the log-string table that probe-rs uses to decode logs.
    println!("cargo:rustc-link-arg-bins=-Tdefmt.x");
}
