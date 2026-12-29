//! A fixed-capacity byte buffer that `write!` can format into.
//!
//! The Pico has no heap, so every line is built in one of these. A write
//! that doesn't fit returns `fmt::Error` and leaves what fitted; callers
//! size the buffer so that can't happen (longest S line ≈ 110 bytes).

use core::fmt;

pub struct LineBuf<const N: usize> {
    buf: [u8; N],
    len: usize,
}

impl<const N: usize> LineBuf<N> {
    pub const fn new() -> Self {
        Self { buf: [0; N], len: 0 }
    }
    pub fn as_bytes(&self) -> &[u8] {
        &self.buf[..self.len]
    }
    pub fn as_str(&self) -> &str {
        // Only ever filled through fmt::Write (valid UTF-8) or push_byte with
        // ASCII from the line reader, which checks.
        core::str::from_utf8(self.as_bytes()).unwrap_or("")
    }
    pub fn len(&self) -> usize {
        self.len
    }
    pub fn is_empty(&self) -> bool {
        self.len == 0
    }
    pub fn clear(&mut self) {
        self.len = 0;
    }
    /// Append one byte; false if full.
    pub fn push_byte(&mut self, b: u8) -> bool {
        if self.len == N {
            return false;
        }
        self.buf[self.len] = b;
        self.len += 1;
        true
    }
}

impl<const N: usize> Default for LineBuf<N> {
    fn default() -> Self {
        Self::new()
    }
}

impl<const N: usize> fmt::Write for LineBuf<N> {
    fn write_str(&mut self, s: &str) -> fmt::Result {
        let b = s.as_bytes();
        if self.len + b.len() > N {
            return Err(fmt::Error);
        }
        self.buf[self.len..self.len + b.len()].copy_from_slice(b);
        self.len += b.len();
        Ok(())
    }
}

/// Splits a byte stream into lines. USB delivers packets, not lines: feed
/// every received byte to `push`; when it returns true, `line()` holds one
/// complete line (without the '\n' or '\r'), valid until the next `push`.
///
/// A line longer than the buffer is thrown away whole (up to the next '\n')
/// rather than handled as a truncated command. Bytes outside printable ASCII
/// are dropped, so `line()` is always valid text.
pub struct LineReader<const N: usize> {
    buf: LineBuf<N>,
    overflow: bool,
    ready: bool,
}

impl<const N: usize> LineReader<N> {
    pub const fn new() -> Self {
        Self { buf: LineBuf::new(), overflow: false, ready: false }
    }

    pub fn push(&mut self, b: u8) -> bool {
        if self.ready {
            self.buf.clear();
            self.ready = false;
        }
        match b {
            b'\n' => {
                if self.overflow {
                    self.overflow = false;
                    self.buf.clear();
                    return false;
                }
                self.ready = true;
                true
            }
            0x20..=0x7e => {
                if !self.buf.push_byte(b) {
                    self.overflow = true;
                }
                false
            }
            _ => false, // '\r' and anything else
        }
    }

    pub fn line(&self) -> &str {
        self.buf.as_str()
    }
}

impl<const N: usize> Default for LineReader<N> {
    fn default() -> Self {
        Self::new()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use core::fmt::Write;

    fn feed<const N: usize>(r: &mut LineReader<N>, s: &str) -> Vec<String> {
        let mut out = Vec::new();
        for b in s.bytes() {
            if r.push(b) {
                out.push(r.line().to_string());
            }
        }
        out
    }

    #[test]
    fn splits_lines_across_packets() {
        let mut r = LineReader::<16>::new();
        assert_eq!(feed(&mut r, "PI"), Vec::<String>::new());
        assert_eq!(feed(&mut r, "NG\r\nSTOP 0\nST"), vec!["PING", "STOP 0"]);
        assert_eq!(feed(&mut r, "OP 1\n"), vec!["STOP 1"]);
    }

    #[test]
    fn drops_overlong_line_whole() {
        let mut r = LineReader::<8>::new();
        assert_eq!(feed(&mut r, "0123456789ABC\nPING\n"), vec!["PING"]);
    }

    #[test]
    fn linebuf_overflow_is_an_error() {
        let mut b = LineBuf::<4>::new();
        assert!(write!(b, "abcd").is_ok());
        assert!(write!(b, "e").is_err());
        assert_eq!(b.as_str(), "abcd");
    }
}
