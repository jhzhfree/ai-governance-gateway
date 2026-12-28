"""Build an unsigned review for an independent signer. Never handles private keys."""
import argparse
import datetime as dt
import json
from pathlib import Path
import re


def distinct_fields(pairs):
    obj = {}
    seen = set()
    for name, value in pairs:
        if not name.isascii() or name.lower() in seen:
            raise ValueError("ambiguous JSON field")
        seen.add(name.lower())
        obj[name] = value
    return obj


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("configuration", type=Path)
    parser.add_argument("--scope", required=True)
    parser.add_argument("--ticket", required=True)
    parser.add_argument("--revision", type=int, required=True)
    parser.add_argument("--minutes", type=int, default=30)
    args = parser.parse_args()
    if not all(re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,79}", s)
               for s in (args.scope, args.ticket)):
        parser.error("invalid scope or ticket")
    if args.revision < 0 or not 1 <= args.minutes <= 1440:
        parser.error("expected current revision and 1..1440 minutes")
    raw = args.configuration.read_bytes()
    try:
        cfg = json.loads(raw.decode("utf-8"), object_pairs_hook=distinct_fields)
    except ValueError:
        parser.error("invalid or ambiguous UTF-8 configuration")
    if (len(raw) > 256 * 1024 or not isinstance(cfg, dict)
            or set(cfg) != {"version", "deployment_residency", "models"}):
        parser.error("expected only the complete provider configuration")
    expires = dt.datetime.now(dt.timezone.utc) + dt.timedelta(minutes=args.minutes)
    header = (f"aigw-provider-v1 {args.scope} {args.revision} "
              f"{expires:%Y-%m-%dT%H:%M:%SZ} {args.ticket}\n")
    with Path(f"{args.revision}.review").open("xb") as output:
        output.write(header.encode("ascii") + raw)


if __name__ == "__main__":
    main()
