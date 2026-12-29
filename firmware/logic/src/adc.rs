//! ADS1115 register values and the raw-count → current conversion.
//!
//! Signal chain per channel (docs/hardware.md):
//!
//!   CT 0–10 V (15 V on overload) → R1 (680k+680k) / R2 (330k) divider
//!   → 0.1 µF → ADS1115 AINx, single-ended, PGA ±4.096 V
//!
//! 10 V at the CT → 1.953 V at the ADC; 15 V → 2.929 V (below VDD = 3.3 V).

/// ADS1115 register pointers.
pub const REG_CONVERSION: u8 = 0x00;
pub const REG_CONFIG: u8 = 0x01;

/// Data rate: 475 samples/s, one conversion ≈ 2.1 ms (+10 % tolerance).
/// Faster than needed (the CT itself responds in ~100 ms) but keeps a full
/// scan of 4 channels per chip at ≈ 12 ms.
pub const DR_475: u16 = 0b110;
/// How long to wait after starting a conversion before reading it.
pub const CONVERSION_WAIT_US: u64 = 3_000;

/// Config word that starts one single-shot conversion of AIN`ch` vs GND.
///
///   bit 15     OS   = 1    start a conversion
///   bits 14:12 MUX  = 1xx  AINx vs GND (100 = AIN0 … 111 = AIN3)
///   bits 11:9  PGA  = 001  ±4.096 V, 125 µV per count
///   bit 8      MODE = 1    single-shot (power down after it)
///   bits 7:5   DR   = 110  475 SPS
///   bits 4:2   comparator defaults
///   bits 1:0   COMP_QUE = 11  comparator off (ALERT pin unused)
pub const fn single_shot_config(ch: u8) -> u16 {
    0x8000 | ((0b100 | (ch as u16 & 0b11)) << 12) | (0b001 << 9) | (1 << 8) | (DR_475 << 5) | 0b11
}

/// How a channel's raw counts become amps. Measured resistor values can be
/// put here per channel later; the nominal ones are 1 % parts.
#[derive(Clone, Copy, Debug)]
pub struct Scale {
    /// Top of the divider (CT+ side), ohms.
    pub r1_ohm: i64,
    /// Bottom of the divider (to GND), ohms.
    pub r2_ohm: i64,
    /// CT range jumper: 10 V output = this many amps (10, 20 or 50).
    pub range_a: i64,
}

/// raw counts → milliamps. Negative counts (noise around 0 V) read as 0.
///
///   µV at the ADC = raw × 125
///   µV at the CT  = that × (R1 + R2) / R2
///   mA            = CT µV × range_A / 10 V / 1000
pub fn raw_to_ma(raw: i16, s: &Scale) -> i64 {
    if raw <= 0 {
        return 0;
    }
    raw as i64 * 125 * (s.r1_ohm + s.r2_ohm) * s.range_a / (s.r2_ohm * 10_000)
}

#[cfg(test)]
mod tests {
    use super::*;

    const S20: Scale = Scale { r1_ohm: 1_360_000, r2_ohm: 330_000, range_a: 20 };

    #[test]
    fn config_words() {
        // AIN0: 1 100 001 1 110 000 11
        assert_eq!(single_shot_config(0), 0b1100_0011_1100_0011);
        assert_eq!(single_shot_config(3), 0b1111_0011_1100_0011);
    }

    #[test]
    fn full_scale_is_range() {
        // 10 V at the CT → 1.9527 V at the ADC → 15622 counts.
        let raw = (10.0 * 330.0 / 1690.0 / 125e-6_f64).round() as i16;
        let ma = raw_to_ma(raw, &S20);
        assert!((ma - 20_000).abs() <= 2, "{ma}");
    }

    #[test]
    fn overload_15v_fits_in_the_pga_range() {
        let v_adc = 15.0 * 330.0 / 1690.0;
        assert!(v_adc < 3.3 && v_adc < 4.096);
    }

    #[test]
    fn negative_and_zero_are_zero() {
        assert_eq!(raw_to_ma(-5, &S20), 0);
        assert_eq!(raw_to_ma(0, &S20), 0);
    }
}
