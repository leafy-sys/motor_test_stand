//! Pi → Pico command parsing. The Pico → Pi reports are written by
//! `station.rs` (they are snapshots of its state). Spec: docs/protocol.md.
//! The Go side is hmi/protocol.go; keep the two in step.

pub const PROTO_VERSION: u32 = 1;
pub const STATIONS: usize = 6;

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Cmd {
    Hello,
    Ping,
    Cfg,
    Lim,
    Seed,
    Start,
    Stop,
    Clear,
    Sim,
}

impl Cmd {
    pub fn name(self) -> &'static str {
        match self {
            Cmd::Hello => "HELLO",
            Cmd::Ping => "PING",
            Cmd::Cfg => "CFG",
            Cmd::Lim => "LIM",
            Cmd::Seed => "SEED",
            Cmd::Start => "START",
            Cmd::Stop => "STOP",
            Cmd::Clear => "CLEAR",
            Cmd::Sim => "SIM",
        }
    }

    /// Number of integer arguments.
    pub fn arity(self) -> usize {
        match self {
            Cmd::Hello | Cmd::Ping => 0,
            Cmd::Cfg => 5,
            Cmd::Lim => 9,
            Cmd::Seed => 4,
            Cmd::Start | Cmd::Sim => 2,
            Cmd::Stop | Cmd::Clear => 1,
        }
    }

    fn from_name(s: &str) -> Option<Cmd> {
        [
            Cmd::Hello,
            Cmd::Ping,
            Cmd::Cfg,
            Cmd::Lim,
            Cmd::Seed,
            Cmd::Start,
            Cmd::Stop,
            Cmd::Clear,
            Cmd::Sim,
        ]
        .into_iter()
        .find(|c| c.name() == s)
    }
}

pub const MAX_ARGS: usize = 9;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Command {
    pub cmd: Cmd,
    pub args: [i64; MAX_ARGS],
}

/// Why a line didn't parse. `name` is the first word as received (cut to
/// 16 characters) so the ERR reply can say which command failed.
#[derive(Debug, PartialEq, Eq)]
pub struct ParseError<'a> {
    pub name: &'a str,
    pub reason: &'static str,
}

pub fn parse_command(line: &str) -> Result<Command, ParseError<'_>> {
    let mut words = line.split_ascii_whitespace();
    let Some(first) = words.next() else {
        return Err(ParseError { name: "?", reason: "syntax" });
    };
    let name = &first[..first.len().min(16)];
    let Some(cmd) = Cmd::from_name(first) else {
        return Err(ParseError { name, reason: "unknown command" });
    };
    let syntax = ParseError { name, reason: "syntax" };
    let mut args = [0i64; MAX_ARGS];
    let mut n = 0;
    for w in words {
        if n == cmd.arity() {
            return Err(syntax); // too many
        }
        args[n] = w.parse().map_err(|_| ParseError { name, reason: "syntax" })?;
        n += 1;
    }
    if n != cmd.arity() {
        return Err(syntax); // too few
    }
    Ok(Command { cmd, args })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_commands() {
        let c = parse_command("CFG 3 1 10 20 0").unwrap();
        assert_eq!(c.cmd, Cmd::Cfg);
        assert_eq!(&c.args[..5], &[3, 1, 10, 20, 0]);
        assert_eq!(parse_command("  PING ").unwrap().cmd, Cmd::Ping);
        let l = parse_command("LIM 1 2000 30000 2000 7500 1500 1000 500 300").unwrap();
        assert_eq!(l.args[8], 300);
    }

    #[test]
    fn rejects_bad_lines() {
        assert_eq!(parse_command("").unwrap_err().reason, "syntax");
        assert_eq!(parse_command("FOO 1").unwrap_err(), ParseError { name: "FOO", reason: "unknown command" });
        assert_eq!(parse_command("STOP").unwrap_err().reason, "syntax");
        assert_eq!(parse_command("STOP 1 2").unwrap_err().reason, "syntax");
        assert_eq!(parse_command("STOP x").unwrap_err().reason, "syntax");
        assert_eq!(parse_command("stop 1").unwrap_err().reason, "unknown command");
    }
}
