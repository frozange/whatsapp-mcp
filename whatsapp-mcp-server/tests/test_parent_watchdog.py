import time

from parent_watchdog import (
    DEFAULT_PARENT_WATCHDOG_S,
    make_spin_probe,
    parse_watchdog_interval_s,
    start_parent_watchdog,
)


def test_parse_defaults():
    assert parse_watchdog_interval_s(None) == DEFAULT_PARENT_WATCHDOG_S
    assert parse_watchdog_interval_s("") == DEFAULT_PARENT_WATCHDOG_S
    assert parse_watchdog_interval_s("nope") == DEFAULT_PARENT_WATCHDOG_S
    assert parse_watchdog_interval_s("0") == DEFAULT_PARENT_WATCHDOG_S


def test_parse_positive_floor():
    assert parse_watchdog_interval_s("2.5") == 2.5
    assert parse_watchdog_interval_s("0.01") == 0.1


def test_watchdog_fires_once():
    hits = []
    start_parent_watchdog(1, 0.05, lambda: hits.append(1), is_parent_gone=lambda _pid: True)
    time.sleep(0.2)
    assert hits == [1]


def _clocks(cpu_steps):
    cpu = iter(cpu_steps)
    wall = iter(range(len(cpu_steps)))
    return {"cpu_clock": lambda: next(cpu), "wall_clock": lambda: float(next(wall))}


def test_spin_probe_fires_after_consecutive_busy_checks():
    probe = make_spin_probe(0.9, 3, **_clocks([0, 1, 2, 3]))
    assert [probe(), probe(), probe()] == [False, False, True]


def test_spin_probe_resets_on_idle_check():
    probe = make_spin_probe(0.9, 2, **_clocks([0, 1, 1, 2, 2.1]))
    assert [probe(), probe(), probe(), probe()] == [False, False, False, False]


def test_watchdog_fires_on_spin_with_parent_alive():
    hits = []
    start_parent_watchdog(
        1, 0.05, lambda: hits.append(1), is_parent_gone=lambda _pid: False, is_spinning=lambda: True
    )
    time.sleep(0.2)
    assert hits == [1]


def test_spin_probe_default_catches_starved_spinner():
    # On a saturated machine a spinning server may only get ~40% of a core.
    probe = make_spin_probe(strikes=2, **_clocks([0, 0.4, 0.8]))
    assert [probe(), probe()] == [False, True]


def test_spin_probe_default_ignores_idle_server():
    probe = make_spin_probe(strikes=2, **_clocks([0, 0.01, 0.02]))
    assert [probe(), probe()] == [False, False]
