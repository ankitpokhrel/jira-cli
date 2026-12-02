"""Exercise list and standalone issue views on a PTY with synthetic data only.

Usage: python3 issues_pty_driver.py [--mode list|view|debug|plain|raw|pipe] [--timeout 35]
    [--jira-binary PATH] [--exit-key q|esc] -- COMMAND [ARG ...]
Paste-only modes paste-lf, paste-crlf, and paste-cr need no CLI binary or HTTP.
COMMAND is normally a Go view test binary with
-test.run=^TestIssueListRenderPTYHelper$ -test.timeout=30s. An explicit container
run -it command may replace it; no container or VM is started by default.
The child environment is allowlisted, with GLAMOUR_STYLE and CI unset.
Exit codes: 0 passes, 1 regression/operational failure, 2 invalid arguments.
"""

import argparse
import base64
import codecs
import errno
import fcntl
import json
import os
import pty
import re
import select
import signal
import struct
import subprocess
import sys
import tempfile
import termios
import time
import unicodedata


DEBUG_DRAFT = b"PTYDEBUGDRAFTNOTREAL"
PASTE_LINES = (
    "PASTELOG /c/r/q", "host=worker.example.invalid", "  status: SENTINEL", "\tindented /c/r/q",
    "", "", "```text", "  line-one / c r q", "\tline-two", "```", "PASTEEND",
)


class Terminal:
    """Track tcell's 120x40 display and answer OSC 10/11 and cursor DSR.

    This is not a general terminal emulator: CSI cursor addressing/movement,
    erase, SGR/modes, charset selection, BEL/ST OSC and split UTF-8/escapes
    cover this fixture. Unsupported CSI fails rather than faking readiness.
    """

    def __init__(
        self, fd: int, expect_ui: bool = True, forbid_diagnostics: bool = False, require_theme: bool = True,
    ) -> None:
        self.fd = fd
        self.expect_ui = expect_ui
        self.require_theme = require_theme
        self.forbidden_output = (
            b"authorization:", b"synthetic-not-a-credential",
            base64.b64encode(b"fixture@example.invalid:synthetic-not-a-credential").lower(),
            b"request details", b"response details", b'"body":',
        ) if forbid_diagnostics else ()
        self.output_tail = b""
        self.cells = [[" "] * 120 for _ in range(40)]
        self.row = self.col = 0
        self.pending = ""
        self.decoder = codecs.getincrementaldecoder("utf-8")("replace")
        self.background_queries = 0
        self.active = False
        self.manual_slash = False
        self.transcript = ""

    def send(self, data: bytes) -> None:
        while data:
            count = os.write(self.fd, data)
            if count == 0:
                raise RuntimeError("PTY write returned zero")
            data = data[count:]

    def text(self) -> str:
        return "\n".join("".join(row) for row in self.cells)

    def csi(self, sequence: str) -> None:
        final, args = sequence[-1], sequence[2:-1]
        if sequence == "\x1b[6n":
            self.send(b"\x1b[1;1R")
            return
        if final in "hl" and args == "?1049":
            if final == "h":
                if not self.expect_ui:
                    raise RuntimeError("static output unexpectedly started an alternate-screen UI")
                if self.require_theme and not self.background_queries:
                    raise RuntimeError("TUI started without a preflight OSC 11 exchange (notty/CI/forced style?)")
                self.active = True
            self.cells = [[" "] * 120 for _ in range(40)]
            self.row = self.col = 0
            return
        if final in "mhlrtq":
            return
        values = [int(value or "0") for value in args.split(";")]
        value = values[0] or 1
        if final in "Hf":
            self.row = value - 1
            self.col = (values[1] or 1) - 1 if len(values) > 1 else 0
        elif final == "G":
            self.col = value - 1
        elif final == "d":
            self.row = value - 1
        elif final == "A":
            self.row -= value
        elif final == "B":
            self.row += value
        elif final == "C":
            self.col += value
        elif final == "D":
            self.col -= value
        elif final == "J" and values[0] in (2, 3):
            self.cells = [[" "] * 120 for _ in range(40)]
        elif final == "K":
            start = 0 if values[0] in (1, 2) else self.col
            end = self.col + 1 if values[0] == 1 else 120
            self.cells[self.row][start:end] = [" "] * (end - start)
        else:
            raise RuntimeError(f"unsupported terminal CSI {sequence!r}")
        self.row = max(0, min(self.row, 39))
        self.col = max(0, min(self.col, 119))

    def osc(self, sequence: str) -> None:
        payload = sequence[2:].removesuffix("\x07").removesuffix("\x1b\\")
        if payload not in ("10;?", "11;?"):
            return
        color = payload[:2]
        # Reply even to late probes, but never let their timeout mask a failure.
        self.send(f"\x1b]{color};rgb:1111/1111/1111\x1b\\".encode())
        if color == "11":
            self.background_queries += 1
            if self.active:
                raise RuntimeError("OSC 11 background query after TUI startup: terminal input collision")

    def feed(self, data: bytes) -> None:
        if self.forbidden_output:
            output = self.output_tail + data.lower()
            if any(marker in output for marker in self.forbidden_output):
                raise RuntimeError("fullscreen --debug emitted HTTP diagnostics or synthetic credentials")
            # Catch dumps split across reads, even if later frames overwrite them.
            self.output_tail = output[-max(map(len, self.forbidden_output)):]
        self.pending += self.decoder.decode(data)
        self.transcript = (self.transcript + data.decode("utf-8", "replace"))[-6000:]
        while self.pending:
            char = self.pending[0]
            if char == "\x1b":
                if len(self.pending) < 2:
                    return
                prefix = self.pending[1]
                if prefix == "[":
                    match = re.match(r"\x1b\[[0-?]*[ -/]*[@-~]", self.pending)
                    if match is None:
                        return
                    sequence = match.group()
                    self.csi(sequence)
                elif prefix == "]":
                    match = re.search(r"\x07|\x1b\\", self.pending)
                    if match is None:
                        return
                    sequence = self.pending[:match.end()]
                    self.osc(sequence)
                elif prefix in "()":
                    if len(self.pending) < 3:
                        return
                    sequence = self.pending[:3]
                else:
                    sequence = self.pending[:2]
                self.pending = self.pending[len(sequence):]
                continue
            self.pending = self.pending[1:]
            if char == "\r":
                self.col = 0
            elif char == "\n":
                self.row = min(self.row + 1, 39)
            elif char == "\b":
                self.col = max(0, self.col - 1)
            elif char >= " " and not unicodedata.combining(char) and char not in "\ufe0e\ufe0f\u200d":
                self.cells[self.row][min(self.col, 119)] = char
                self.col = min(119, self.col + (2 if unicodedata.east_asian_width(char) in "WF" else 1))


class PasteScenario:
    """Check real paste bytes, editor rows, and explicit submits without Jira transport."""

    def __init__(self, mode: str, submit_path: str) -> None:
        self.separator = {"paste-lf": "\n", "paste-crlf": "\r\n", "paste-cr": "\r"}[mode]
        self.submit_path = submit_path
        self.kind = "comment"
        self.phase = "paste details"

    def send_paste(self, terminal: Terminal) -> None:
        attributes = termios.tcgetattr(terminal.fd)
        if attributes[0] & (termios.ICRNL | termios.INLCR | termios.IGNCR):
            raise RuntimeError("PTY input would translate pasted newline bytes")
        if attributes[3] & (termios.ICANON | termios.ECHO):
            raise RuntimeError("paste requires the TUI's raw, non-echoing terminal")
        terminal.send(b"\x1b[200~" + self.separator.join(PASTE_LINES).encode() + b"\x1b[201~")

    def check_rows(self, screen: str) -> None:
        rows = screen.splitlines()
        starts = [index for index, row in enumerate(rows) if PASTE_LINES[0] in row]
        if len(starts) != 1:
            raise RuntimeError("paste did not retain its first editor row")
        start = starts[0]
        column = rows[start].index(PASTE_LINES[0])
        actual = [row[column:-1].rstrip() for row in rows[start:start + len(PASTE_LINES)]]
        expected = [line.replace("\t", " " * 4) for line in PASTE_LINES]
        if actual != expected:
            raise RuntimeError(f"multiline {self.kind} editor rows={actual!r}, want={expected!r}")

    def advance(self, terminal: Terminal, screen: str) -> None:
        if "Post failed:" in screen or "Reply not confirmed;" in screen:
            raise RuntimeError(f"synthetic paste callback rejected the draft: {screen!r}")
        if self.phase == "paste editor rows" and (
            "Posting..." in screen or f"{self.kind.title()} posted." in screen
        ):
            raise RuntimeError("paste submitted before explicit CtrlS")
        if self.phase == "paste details" and "PASTEREADY comment=0 reply=0" in screen:
            if not terminal.active:
                raise RuntimeError("paste fixture did not start its real TUI")
            terminal.send(b"c")
            self.phase = "paste composer"
        elif self.phase == "paste picker" and "Which thread do you want to reply to?" in screen and "PASTETHREAD" in screen:
            terminal.send(b"\r")
            self.phase = "paste composer"
        elif self.phase == "paste composer" and f"{self.kind.title()} for PASTE-1:" in screen:
            self.send_paste(terminal)
            self.phase = "paste editor rows"
        elif self.phase == "paste editor rows" and "PASTEEND" in screen:
            self.check_rows(screen)
            # The callback rejects any invocation before this permission and CtrlS.
            with open(self.submit_path, "w", encoding="ascii") as marker:
                marker.write(self.kind)
            terminal.send(b"\x13")
            self.phase = "paste submitted"
        elif self.phase == "paste submitted":
            ready = "PASTEREADY comment=1 reply=" + ("0" if self.kind == "comment" else "1")
            if ready in screen and f"{self.kind.title()} posted." in screen:
                if self.kind == "comment":
                    self.kind = "reply"
                    terminal.send(b"r")
                    self.phase = "paste picker"
                else:
                    terminal.send(b"q")
                    self.phase = "clean exit"


def _controlling_terminal() -> None:
    os.setsid()
    fcntl.ioctl(0, termios.TIOCSCTTY, 0)


def run(command: list[str], timeout: float, mode: str, cli: str, exit_key: str) -> None:
    """Run a bounded scenario, sending input only after its expected screen appears."""
    master, slave = pty.openpty()
    process = None
    paste = mode.startswith("paste-")
    interactive = mode in ("list", "view", "debug") or paste
    terminal = Terminal(master, expect_ui=interactive, forbid_diagnostics=mode == "debug", require_theme=not paste)
    phase = "paste details" if paste else "list" if mode == "list" else "selected issue" if interactive else "static output"
    settle_at = 0.0
    deadline = time.monotonic() + timeout
    try:
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))
        with tempfile.TemporaryDirectory(prefix="jira-render-pty-") as home:
            environment = {
                "PATH": os.environ.get("PATH", os.defpath),
                "HOME": home, "XDG_CONFIG_HOME": home,
                "TERM": "xterm-256color", "COLORTERM": "truecolor", "LANG": "C.UTF-8",
                "JIRA_CLI_RENDER_PTY_HELPER": "1",
                "JIRA_CLI_RENDER_PTY_MODE": mode,
                "JIRA_CLI_RENDER_PTY_CLI": cli,
            }
            paste_scenario = None
            if paste:
                submit_path = os.path.join(home, "paste-submit")
                environment["JIRA_CLI_RENDER_PTY_SUBMIT_FILE"] = submit_path
                paste_scenario = PasteScenario(mode, submit_path)
            process = subprocess.Popen(
                command, stdin=slave, stdout=slave, stderr=slave,
                env=environment, preexec_fn=_controlling_terminal,
            )
            os.close(slave)
            slave = -1
            while True:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise RuntimeError(f"deadline waiting for {phase}; screen={terminal.text()!r}")
                wait = remaining
                if phase == "settled initial issue":
                    wait = min(wait, max(0, settle_at - time.monotonic()))
                ready, _, _ = select.select([master], [], [], wait)
                if ready:
                    try:
                        data = os.read(master, 65536)
                    except OSError as error:
                        if error.errno != errno.EIO:
                            raise
                        data = b""
                    if not data:
                        break
                    terminal.feed(data)
                screen = terminal.text()
                if not terminal.manual_slash and "Which ticket would you like to view?" in screen:
                    raise RuntimeError("unsolicited ticket prompt before manual slash")
                if paste_scenario is not None:
                    paste_scenario.advance(terminal, screen)
                    phase = paste_scenario.phase
                    continue
                if mode in ("view", "debug") and "ROOTLISTREADY" in screen:
                    raise RuntimeError("standalone view unexpectedly returned to a list")
                if phase == "list" and "ROOTLISTREADY" in screen and "ROOTLISTSTATE" in screen:
                    if not terminal.active or not terminal.background_queries:
                        raise RuntimeError("list frame without real preflight background detection")
                    terminal.send(b"v")
                    phase = "selected issue"
                elif (phase == "selected issue" and "FIRST-1" in screen
                      and "SELECTEDTITLE" in screen and "SELECTEDBODY" in screen):
                    if not terminal.active or not terminal.background_queries:
                        raise RuntimeError("initial details missing real preflight background detection or TUI")
                    if mode in ("view", "debug"):
                        # Give leftover theme replies time to surface before sending any input.
                        settle_at = time.monotonic() + 0.35
                        phase = "settled initial issue"
                    else:
                        terminal.manual_slash = True
                        terminal.send(b"/")
                        phase = "manual prompt"
                elif phase == "settled initial issue" and time.monotonic() >= settle_at:
                    terminal.manual_slash = True
                    terminal.send(b"/")
                    phase = "manual prompt"
                elif phase == "manual prompt" and "Which ticket would you like to view?" in screen:
                    terminal.send(b"SECOND-2\r")
                    phase = "navigated issue"
                elif (phase == "navigated issue" and "NAVIGATEDTITLE" in screen and "NAVIGATEDBODY" in screen
                      and "Which ticket would you like to view?" not in screen):
                    terminal.manual_slash = False
                    terminal.send(b"\x12")
                    phase = "refreshed issue"
                elif phase == "refreshed issue" and "REFRESHEDTITLE" in screen and "REFRESHEDBODY" in screen:
                    terminal.manual_slash = True
                    terminal.send(b"/")
                    phase = "cancel prompt" if mode == "list" else "numeric prompt"
                elif phase == "numeric prompt" and "Which ticket would you like to view?" in screen:
                    terminal.send(b"3\r")
                    phase = "numeric issue"
                elif (phase == "numeric issue" and "SECOND-3" in screen
                      and "NUMERICTITLE" in screen and "NUMERICBODY" in screen
                      and "Which ticket would you like to view?" not in screen):
                    terminal.manual_slash = False
                    terminal.send(b"\x1b[15~")
                    phase = "numeric refreshed issue"
                elif (phase == "numeric refreshed issue" and "NUMERICREFRESHEDTITLE" in screen
                      and "NUMERICREFRESHEDBODY" in screen):
                    terminal.send(b"c")
                    phase = "composer"
                elif phase == "composer" and "New comment" in screen and "Comment for SECOND-3:" in screen:
                    if mode == "debug":
                        terminal.send(DEBUG_DRAFT)
                        phase = "draft ready"
                    else:
                        terminal.send(b"\x1b")
                        phase = "cancelled composer"
                elif phase == "draft ready" and DEBUG_DRAFT.decode() in screen and "New comment" in screen:
                    terminal.send(b"\x13")
                    phase = "posted comment"
                elif (phase == "posted comment" and "Comment posted." in screen and "New comment" not in screen
                      and "POSTEDTITLE" in screen and "POSTEDBODY" in screen):
                    if DEBUG_DRAFT.decode() in screen:
                        raise RuntimeError("posted draft leaked outside the composer")
                    terminal.send(b"q")
                    phase = "clean exit"
                elif (phase == "cancelled composer" and "New comment" not in screen and "SECOND-3" in screen
                      and "NUMERICREFRESHEDTITLE" in screen and "NUMERICREFRESHEDBODY" in screen):
                    terminal.manual_slash = True
                    terminal.send(b"/")
                    phase = "cancel prompt"
                elif phase == "cancel prompt" and "Which ticket would you like to view?" in screen:
                    terminal.send(b"\x1b")
                    phase = "cancelled prompt"
                elif phase == "cancelled prompt" and "Which ticket would you like to view?" not in screen:
                    expected = ("SECOND-2", "REFRESHEDTITLE", "REFRESHEDBODY") if mode == "list" else (
                        "SECOND-3", "NUMERICREFRESHEDTITLE", "NUMERICREFRESHEDBODY"
                    )
                    if all(text in screen for text in expected):
                        terminal.manual_slash = False
                        if mode != "list" and exit_key == "q":
                            terminal.send(b"q")
                            phase = "clean exit"
                        else:
                            terminal.send(b"\x1b")
                            phase = "back first issue" if mode == "list" else "back refreshed issue"
                elif (phase == "back refreshed issue" and "SECOND-2" in screen
                      and "REFRESHEDTITLE" in screen and "REFRESHEDBODY" in screen
                      and "NUMERICREFRESHEDTITLE" not in screen and "NUMERICREFRESHEDBODY" not in screen):
                    terminal.send(b"\x1b")
                    phase = "back first issue"
                elif (phase == "back first issue" and "FIRST-1" in screen
                      and "SELECTEDTITLE" in screen and "SELECTEDBODY" in screen
                      and "REFRESHEDTITLE" not in screen):
                    terminal.send(b"\x1b")
                    phase = "restored list" if mode == "list" else "clean exit"
                elif (phase == "restored list" and "FIRST-1" in screen
                      and "ROOTLISTREADY" in screen and "ROOTLISTSTATE" in screen
                      and "SELECTEDTITLE" not in screen and "SELECTEDBODY" not in screen):
                    terminal.send(b"\x03")
                    phase = "clean exit"
            status = process.wait(timeout=max(0.1, deadline - time.monotonic()))
            if status != 0 or (interactive and phase != "clean exit"):
                tail = re.sub(r"\x1b\[[0-?]*[ -/]*[@-~]", "", terminal.transcript)[-600:]
                raise RuntimeError(f"child exit={status}, phase={phase}; fixture tail={tail!r}")
            if terminal.pending.startswith("\x1b"):
                raise RuntimeError("child ended with an incomplete terminal escape")
            if not interactive:
                if terminal.active or terminal.background_queries:
                    raise RuntimeError("static output performed interactive terminal initialization")
                if "SELECTEDTITLE" not in terminal.transcript or "SELECTEDBODY" not in terminal.transcript:
                    raise RuntimeError(f"static output missing initial issue: {terminal.transcript!r}")
                if mode == "raw":
                    start = terminal.transcript.find("{")
                    try:
                        issue, _ = json.JSONDecoder().raw_decode(terminal.transcript[start:])
                    except json.JSONDecodeError as error:
                        raise RuntimeError("--raw did not preserve JSON output") from error
                    if issue.get("key") != "FIRST-1" or issue.get("fields", {}).get("summary") != "SELECTEDTITLE":
                        raise RuntimeError("--raw returned the wrong synthetic issue")
                print(f"PASS: {mode} static FIRST-1 output, no UI, no OSC11, no input")
            elif paste:
                if terminal.background_queries:
                    raise RuntimeError("plain synthetic paste fixture unexpectedly probed the terminal theme")
                print(f"PASS: {mode} raw bracketed paste; exact comment/reply rows and LF drafts; one explicit submit each")
            else:
                if terminal.background_queries != 1:
                    raise RuntimeError(f"expected one preflight OSC11 query, got {terminal.background_queries}")
                if mode == "list":
                    actions = "v, /SECOND-2, CtrlR, /Esc cancel, Esc => cached FIRST-1, Esc => original list, CtrlC"
                elif mode == "debug":
                    actions = "--debug, c, synthetic draft, CtrlS, posted, q; no HTTP/auth/body dumps"
                else:
                    actions = "direct FIRST-1, /SECOND-2, CtrlR, /3 => SECOND-3, F5, c/Esc and /Esc cancel; "
                    actions += (
                        "Esc => cached SECOND-2, Esc => cached FIRST-1, Esc exits root" if exit_key == "esc"
                        else "q exits with history"
                    )
                print(f"PASS: preflight OSC11={terminal.background_queries}, active OSC11=0; {actions}")
    finally:
        # Closing the master first also releases Darwin's pending tty drain.
        os.close(master)
        if slave != -1:
            os.close(slave)
        if process is not None and process.poll() is None:
            os.killpg(process.pid, signal.SIGKILL)
            process.wait(timeout=5)


def main() -> int:
    """Parse an explicit helper command; never discover Jira config or a VM."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--timeout", type=float, default=35)
    parser.add_argument(
        "--mode", choices=("list", "view", "debug", "plain", "raw", "pipe", "paste-lf", "paste-crlf", "paste-cr"),
        default="list",
    )
    parser.add_argument("--jira-binary", default="")
    parser.add_argument("--exit-key", choices=("q", "esc"), default="q")
    parser.add_argument("command", nargs=argparse.REMAINDER)
    args = parser.parse_args()
    command = args.command[1:] if args.command[:1] == ["--"] else args.command
    if not command or args.timeout <= 0:
        parser.error("a helper command and positive timeout are required")
    if args.mode != "list" and not args.mode.startswith("paste-") and not args.jira_binary:
        parser.error("standalone CLI scenarios require --jira-binary")
    try:
        run(command, args.timeout, args.mode, args.jira_binary, args.exit_key)
    except (OSError, RuntimeError, subprocess.TimeoutExpired) as error:
        print(f"FAIL: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
