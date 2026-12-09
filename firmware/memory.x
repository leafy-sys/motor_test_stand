/* RP2040 memory map, used by the linker (via build.rs).
 *
 * Flash is mapped at 0x1000_0000. Its first 256 bytes (BOOT2) hold the
 * second-stage bootloader that sets up the external QSPI flash chip;
 * embassy-rp supplies it. Our program starts right after it.
 *
 * Flash size: 2 MB is the official Pico's size. Clone boards may have
 * more (often 4/8/16 MB). Declaring less than the chip has is safe;
 * declaring more is not. Revisit when persistent cycle-count storage
 * needs a flash region at the end. */
MEMORY {
    BOOT2 : ORIGIN = 0x10000000, LENGTH = 0x100
    FLASH : ORIGIN = 0x10000100, LENGTH = 2048K - 0x100

    /* All 264 KB of SRAM as one block (four striped 64 KB banks plus two
     * 4 KB scratch banks). */
    RAM   : ORIGIN = 0x20000000, LENGTH = 264K
}
