"""Parent-liveness watchdog for stdio MCP servers.

When an intermediate wrapper keeps stdin open after the client dies, the
Python MCP stdio loop never sees EOF and the process leaks forever (swap
thrash). This watchdog exits once os.getppid() changes from the original
parent (POSIX reparenting).

Soft stdin EOF is intentional: do NOT hard-exit on EOF alone. One-shot
pipe clients must be able to finish in-flight handlers. Hard exit is
reserved for parent-watchdog reparent (and OS signals installed by the
host process).

The same thread also runs a spin guard. On Windows, getppid() never changes,
so the reparent probe cannot fire; and on 2026-10-16 nine idle servers whose
clients were still alive sat at 100% of a core each in the asyncio IOCP loop
for as long as nobody killed them. If the process burns more than
SPIN_CPU_RATIO (25%) of a core for SPIN_STRIKES consecutive checks, it exits:
an idle server never reaches that level, while a spinner starved by a
saturated machine still does.
Subprocess CPU (whisper.cpp transcription) is not counted by process_time().
"""

from __future__ import annotations

import os
import sys
import threading
import time
from collections.abc import Callable

DEFAULT_PARENT_WATCHDOG_S = 30.0
MIN_PARENT_WATCHDOG_S = 0.1
SPIN_CPU_RATIO = 0.25
SPIN_STRIKES = 4


def make_spin_probe(
    ratio: float = SPIN_CPU_RATIO,
    strikes: int = SPIN_STRIKES,
    *,
    cpu_clock: Callable[[], float] = time.process_time,
    wall_clock: Callable[[], float] = time.monotonic,
) -> Callable[[], bool]:
    """Return a probe that is True once CPU use stayed above ratio for strikes checks."""
    state = {"cpu": cpu_clock(), "wall": wall_clock(), "hits": 0}

    def _probe() -> bool:
        cpu, wall = cpu_clock(), wall_clock()
        elapsed = wall - state["wall"]
        busy = elapsed > 0 and (cpu - state["cpu"]) / elapsed >= ratio
        state["cpu"], state["wall"] = cpu, wall
        state["hits"] = state["hits"] + 1 if busy else 0
        return state["hits"] >= strikes

    return _probe


def parse_watchdog_interval_s(raw: str | None) -> float:
    if raw is None or raw.strip() == "":
        return DEFAULT_PARENT_WATCHDOG_S
    try:
        value = float(raw)
    except ValueError:
        return DEFAULT_PARENT_WATCHDOG_S
    if value <= 0:
        return DEFAULT_PARENT_WATCHDOG_S
    return max(value, MIN_PARENT_WATCHDOG_S)


def start_parent_watchdog(
    parent_pid: int,
    interval_s: float,
    on_dead: Callable[[], None],
    *,
    is_parent_gone: Callable[[int], bool] | None = None,
    is_spinning: Callable[[], bool] | None = None,
) -> threading.Thread:
    parent_gone = is_parent_gone or (lambda pid: os.getppid() != pid)
    spinning = is_spinning or (lambda: False)

    def probe(pid: int) -> bool:
        return parent_gone(pid) or spinning()

    fired = {"value": False}

    def _loop() -> None:
        while not fired["value"]:
            if probe(parent_pid):
                fired["value"] = True
                on_dead()
                return
            time.sleep(interval_s)

    thread = threading.Thread(target=_loop, name="mcp-parent-watchdog", daemon=True)
    thread.start()
    return thread


def install_stdio_parent_watchdog(
    env_name: str,
    *,
    parent_pid: int | None = None,
) -> None:
    # Prefer a pid captured before any await in main — getppid() is dynamic.
    pinned = os.getppid() if parent_pid is None else parent_pid
    interval = parse_watchdog_interval_s(os.environ.get(env_name))

    spin_probe = make_spin_probe()
    spun = {"value": False}

    def _spinning() -> bool:
        spun["value"] = spin_probe()
        return spun["value"]

    def _exit() -> None:
        if spun["value"]:
            print("mcp-parent-watchdog: sustained CPU spin, exiting", file=sys.stderr, flush=True)
        os._exit(0)

    start_parent_watchdog(pinned, interval, _exit, is_spinning=_spinning)
