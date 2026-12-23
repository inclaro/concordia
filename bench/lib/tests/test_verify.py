import json

import pytest

from concordia_bench import verify
from concordia_bench.checks import CHECKS


def write_spec(tmp_path, text):
    path = tmp_path / "spec.yaml"
    path.write_text(text)
    return path


def test_load_spec_accepts_known_types(tmp_path):
    spec = write_spec(tmp_path, "repo: fzf\nchecks:\n  - {id: a, type: model_valid, dimension: workspace, weight: 2}\n")
    assert verify.load_spec(spec)["checks"][0]["type"] == "model_valid"


def test_load_spec_names_unknown_type(tmp_path):
    spec = write_spec(tmp_path, "repo: fzf\nchecks:\n  - {id: a, type: bogus_check, dimension: workspace}\n")
    with pytest.raises(ValueError, match="bogus_check"):
        verify.load_spec(spec)


@pytest.mark.parametrize(
    "text",
    [
        "checks: []\n",
        "repo: r\nchecks:\n  - {id: a, type: model_valid, dimension: nope}\n",
        "repo: r\nchecks:\n  - {id: a, type: model_valid}\n",
        "repo: r\nchecks:\n  - {id: a, type: model_valid, dimension: workspace}\n  - {id: a, type: model_valid, dimension: workspace}\n",
    ],
)
def test_load_spec_rejects_malformed(tmp_path, text):
    with pytest.raises(ValueError):
        verify.load_spec(write_spec(tmp_path, text))


def test_registry_covers_plan_types():
    assert set(CHECKS) == {
        "committed", "model_valid", "calm_nodes", "relationships", "bound_nodes", "rules_declared", "results",
        "command", "yaml_file", "deterministic", "review_report", "waived", "workflow", "report_outputs",
        "reports_on_mutation", "branches_unchanged",
    }


@pytest.fixture
def env(tmp_path, monkeypatch):
    app, logs = tmp_path / "app", tmp_path / "logs"
    app.mkdir()
    monkeypatch.setenv("CONCORDIA_BENCH_APP", str(app))
    monkeypatch.setenv("CONCORDIA_BENCH_LOGS", str(logs))
    return app, logs


def test_main_writes_zero_reward_on_bad_spec(env, tmp_path):
    _, logs = env
    spec = write_spec(tmp_path, "repo: r\nchecks:\n  - {id: a, type: bogus, dimension: workspace}\n")
    assert verify.main(["verify", str(spec)]) == 0
    assert json.loads((logs / "reward.json").read_text()) == {"reward": 0.0}
    assert verify.main(["verify", str(tmp_path / "missing.yaml")]) == 0


def test_main_scores_records_crashes_and_copies_artifacts(env, tmp_path):
    app, logs = env
    (app / "concordia.yaml").write_text("report:\n  outputs:\n    - {format: junit, path: r.xml}\n")
    (app / "build" / "concordia").mkdir(parents=True)
    (app / "build" / "concordia" / "results.json").write_text("{}")
    (app / "review.json").write_text("{}")
    spec = write_spec(
        tmp_path,
        """repo: r
checks:
  - {id: out, type: report_outputs, dimension: workspace, weight: 3, outputs: [{format: junit, path: r.xml}]}
  - {id: crash, type: review_report, dimension: reporting, path: missing.json, expectVerdict: pass, expectViolations: []}
  - {id: known, type: report_outputs, dimension: detection, xfail: gap, outputs: [{format: sarif, path: s}]}
""",
    )
    assert verify.main(["verify", str(spec)]) == 0
    assert json.loads((logs / "reward.json").read_text()) == {"reward": 0.75, "workspace": 1.0, "reporting": 0.0}
    details = {d["id"]: d for d in json.loads((logs / "reward-details.json").read_text())}
    assert details["out"]["passed"] and not details["crash"]["passed"]
    assert "No such file" in details["crash"]["detail"]
    assert details["known"]["xfail"] == "gap" and not details["known"]["passed"]
    for name in ("concordia.yaml", "review.json", "build/concordia/results.json"):
        assert (logs / "artifacts" / name).is_file()


def _setup_grouping_repo(tmp_path, monkeypatch):
    import subprocess
    from test_runner import make_mutation

    app, home, logs = tmp_path / "app", tmp_path / "home", tmp_path / "logs"
    app.mkdir()
    (app / ".gitignore").write_text("build/\n")
    (app / "keep.txt").write_text("keep\n")
    for cmd in (["init", "-q", "-b", "main"], ["config", "user.email", "t@t"], ["config", "user.name", "t"], ["add", "-A"], ["commit", "-q", "-m", "init"]):
        subprocess.run(["git", *cmd], cwd=app, check=True)
    make_mutation(home, repo="r", name="m")
    monkeypatch.setenv("CONCORDIA_BENCH_APP", str(app))
    monkeypatch.setenv("CONCORDIA_BENCH_HOME", str(home))
    monkeypatch.setenv("CONCORDIA_BENCH_LOGS", str(logs))
    return app, logs


def _record_grouping_calls(monkeypatch, app):
    from concordia_bench import runner

    seen = {"index": 0, "apply": 0, "revert": 0}
    real_run, real_apply, real_revert = runner.run, runner.apply_mutation, runner.revert

    def fake_run(argv, cwd=None, timeout=runner.DEFAULT_TIMEOUT, env=None):
        if argv and argv[0] == "concordia":
            if "index" in argv:
                seen["index"] += 1
            if "check" in argv:
                path = app / runner.RESULTS_PATH
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text('{"schemaVersion": "1.1", "findings": []}')
            return runner.Completed(0, "", "")
        return real_run(argv, cwd=cwd, timeout=timeout, env=env)

    def fake_apply(*args, **kwargs):
        seen["apply"] += 1
        return real_apply(*args, **kwargs)

    def fake_revert(*args, **kwargs):
        seen["revert"] += 1
        return real_revert(*args, **kwargs)

    monkeypatch.setattr(runner, "run", fake_run)
    monkeypatch.setattr(runner, "apply_mutation", fake_apply)
    monkeypatch.setattr(runner, "revert", fake_revert)
    return seen


def test_main_groups_shared_mutations_and_preserves_order(tmp_path, monkeypatch):
    app, logs = _setup_grouping_repo(tmp_path, monkeypatch)
    seen = _record_grouping_calls(monkeypatch, app)
    spec = write_spec(
        tmp_path,
        """repo: r
checks:
  - {id: mut-1, type: results, dimension: detection, mutations: [m], expectExit: 0}
  - {id: head-1, type: results, dimension: detection, expectExit: 0}
  - {id: mut-2, type: results, dimension: detection, mutations: [m], expectExit: 0}
  - {id: newbr, type: results, dimension: detection, branch: tmp-br, newBranch: true, expectExit: 0}
  - {id: head-2, type: results, dimension: detection, expectExit: 0}
""",
    )
    assert verify.main(["verify", str(spec)]) == 0
    details = json.loads((logs / "reward-details.json").read_text())
    assert [d["id"] for d in details] == ["mut-1", "head-1", "mut-2", "newbr", "head-2"]
    assert all(d["passed"] for d in details)
    assert seen["apply"] == 1 and seen["revert"] == 1
    assert seen["index"] == 2  # once for HEAD (same SHA as newBranch), once for shared mutation group


def test_main_catches_group_preparation_failure(tmp_path, monkeypatch):
    app, logs = _setup_grouping_repo(tmp_path, monkeypatch)
    _record_grouping_calls(monkeypatch, app)
    spec = write_spec(
        tmp_path,
        """repo: r
checks:
  - {id: missing-branch, type: results, dimension: detection, branch: does-not-exist, expectExit: 0}
  - {id: head-ok, type: results, dimension: detection, expectExit: 0}
""",
    )
    assert verify.main(["verify", str(spec)]) == 0
    details = {d["id"]: d for d in json.loads((logs / "reward-details.json").read_text())}
    assert not details["missing-branch"]["passed"]
    assert details["head-ok"]["passed"]
    assert (logs / "reward.json").is_file()


def test_command_invalidates_cached_index_before_later_check(tmp_path, monkeypatch):
    app, logs = _setup_grouping_repo(tmp_path, monkeypatch)
    seen = _record_grouping_calls(monkeypatch, app)
    spec = write_spec(
        tmp_path,
        """repo: r
checks:
  - {id: head-1, type: results, dimension: detection, expectExit: 0}
  - {id: mut-1, type: results, dimension: detection, mutations: [m], expectExit: 0}
  - {id: cmd, type: command, dimension: governance, argv: ["true"], expectExit: 0}
  - {id: head-2, type: results, dimension: detection, expectExit: 0}
""",
    )
    assert verify.main(["verify", str(spec)]) == 0
    details = {d["id"]: d for d in json.loads((logs / "reward-details.json").read_text())}
    assert all(d["passed"] for d in details.values())
    assert seen["index"] == 3  # head-1, head-2 (after command invalidated index), and mut-1 group
