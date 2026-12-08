import copy
import json
import sys


def load_report(path):
    with open(path, encoding="utf-8") as report:
        rows = json.load(report)
    result = {(row["mode"], row["case"]): row for row in rows}
    assert len(result) == len(rows), "duplicate fixture observation"
    return result


def cache_observation(row):
    frames = [
        frame["usage"]
        for frame in row["wire"]
        if isinstance(frame, dict) and isinstance(frame.get("usage"), dict)
    ]
    if row["case"] == "malformed":
        assert not frames, ("corrupt cached_tokens emitted success usage", row)
        return "no_usage"
    assert len(frames) == 1, ("expected exactly one usage object", row)
    details = frames[0].get("prompt_tokens_details", {})
    if "cached_tokens" not in details:
        return "missing"
    value = details["cached_tokens"]
    if value is None:
        return "null"
    assert type(value) is int, ("cache count must be an integer", row)
    return str(value)


def remove_cache_field(row, baseline_row):
    result = copy.deepcopy(row)
    # Removing an output field may leave its newly created parent empty. Keep
    # an empty parent when it already existed in the baseline, so unrelated
    # container presence remains part of the comparison.
    for index, frame in enumerate(result["wire"]):
        if not isinstance(frame, dict) or not isinstance(frame.get("usage"), dict):
            continue
        details = frame["usage"].get("prompt_tokens_details")
        if isinstance(details, dict) and "cached_tokens" in details:
            del details["cached_tokens"]
            old_frame = baseline_row["wire"][index]
            old_details = old_frame.get("usage", {}).get("prompt_tokens_details")
            if not details and old_details is None:
                del frame["usage"]["prompt_tokens_details"]
    return result


def main(baseline_path, candidate_path):
    baseline = load_report(baseline_path)
    candidate = load_report(candidate_path)
    expected = {
        "missing": ("missing", "missing"),
        "null": ("missing", "null"),
        "zero": ("missing", "0"),
        "positive": ("8", "8"),
        "zero_with_other_details": ("missing", "0"),
        "alias_null": ("missing", "null"),
        "canonical_over_alias": ("missing", "missing"),
        "nested_over_root": ("missing", "0"),
        "root_only": ("missing", "0"),
        "malformed": ("no_usage", "no_usage"),
    }
    assert baseline.keys() == candidate.keys() == {
        (mode, name) for mode in ("sse", "json") for name in expected
    }, "missing or unexpected observations"
    for (mode, name), old in sorted(baseline.items()):
        new = candidate[mode, name]
        observed = cache_observation(old), cache_observation(new)
        assert observed == expected[name], (mode, name, observed, expected[name])
        assert len(old["wire"]) == len(new["wire"]), (mode, name, "different number of frames")
        assert remove_cache_field(old, old) == remove_cache_field(new, old), (
            mode, name, "unexpected wire, status, routing or billing difference", old, new
        )
        if name != "malformed":
            assert len(old["billing"]) == 1, ("one successful billing command expected", mode, name)
        billed = len(new["billing"] or [])
        print(f"{mode:4} {name:27} cached_tokens {observed[0]} -> {observed[1]}  billing_commands={billed}")


if __name__ == "__main__":
    main(*sys.argv[1:])
