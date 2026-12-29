//! Everything the station controller *decides*, kept apart from the
//! hardware so it can be tested on a PC (`cargo test` in this folder).
//!
//! - [`protocol`]: the Pi ↔ Pico line protocol (docs/protocol.md).
//! - [`station`]: cycle timing, trip rules, the command handler. A line-by-
//!   line port of the HMI's virtual Pico (hmi/vpico.go, hmi/faults.go).
//! - [`adc`]: ADS1115 register values and raw counts → milliamps.
//! - [`line`]: a fixed-size text buffer (no heap on the Pico).

#![cfg_attr(not(test), no_std)]

pub mod adc;
pub mod line;
pub mod protocol;
pub mod station;
