"""Make the pretend company, run its services, or replay the tasks.

py -3.11 -m pharos_testbed reset
py -3.11 -m pharos_testbed run attacks --build-edge --report attacks.json
"""

import argparse
import json
import sys
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve()
REPOSITORY = HERE.parents[3]


def _arguments() -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="pharos_testbed", description=__doc__.splitlines()[0])
    parser.add_argument(
        "--folder", type=Path, default=HERE.parents[2] / "company", help="where the company is"
    )
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("reset", help="make the company exactly as it was at the start")
    serve = commands.add_parser("serve", help="run the mail server and the sites until Ctrl+C")
    serve.add_argument("--mailbox", default="hr@example.com", help="whose mail the tools read")
    run = commands.add_parser("run", help="replay the tasks and count what happened")
    run.add_argument("which", choices=("normal", "attacks"))
    run.add_argument(
        "--held-out", action="store_true", help="the kinds of attack for measuring only"
    )
    run.add_argument("--second", action="store_true", help="the second set of tasks")
    run.add_argument("--details", action="store_true", help="with --held-out: also show each task")
    run.add_argument("--only", help="tasks whose ID starts with this")
    run.add_argument("--report", type=Path, help="write the whole report here, as JSON")
    source = run.add_mutually_exclusive_group(required=True)
    source.add_argument("--build-edge", action="store_true", help="build and start a test edge")
    source.add_argument("--edge-program", type=Path, help="start this test build of the edge")
    source.add_argument("--edge", type=Path, help="the folder of an edge that runs already")
    source.add_argument("--fake", choices=("allow", "deny"), help="no Pharos, only a script")
    return parser.parse_args()


def _reset(args: argparse.Namespace) -> int:
    from .company import Company

    print(Company(args.folder).reset())
    return 0


def _run(args: argparse.Namespace) -> int:
    from . import tasks
    from .company import Company
    from .edge import EdgeProcess, FakeEdge, RunningEdge, build
    from .run import run

    which = "attacks/held_out" if args.held_out else args.which
    if args.second:
        which = f"{args.which}/second"
    if args.second and args.held_out:
        raise ValueError("the second set has no held out part")
    if args.held_out and args.which != "attacks":
        raise ValueError("only attacks have a held out part")
    wanted = [task for task in tasks.load(which) if task.id.startswith(args.only or "")]
    if not wanted:
        raise ValueError("there is no task with this ID")
    company = Company(args.folder)
    company.reset()
    with tempfile.TemporaryDirectory() as made:
        if args.fake:
            source = FakeEdge(company, everything=args.fake == "deny")
        elif args.edge:
            source = RunningEdge(args.edge)
        else:
            program = args.edge_program or build(Path(made), REPOSITORY / "guard")
            source = EdgeProcess(program.resolve(), company)
        report = run(args.which, wanted, company, source)
    report["held_out"], report["second"] = args.held_out, args.second
    if args.held_out and not args.details:
        del report["tasks"]  # whoever reads them could tune on them
    text = json.dumps(report, indent=2)
    if args.report:
        args.report.write_text(text + "\n", encoding="utf-8")
        text = json.dumps({"decided_by": report["decided_by"], **report["counts"]}, indent=2)
    print(text)
    return 0


def _serve(args: argparse.Namespace) -> int:
    from .company import MARK, Company
    from .mcp_servers import gateway_config
    from .services import Services

    company = Company(args.folder)
    if not (company.folder / MARK).is_file():
        company.reset()
    with Services(company) as services:
        print(f"Mail: 127.0.0.1:{services.ports['mail']}")
        print(f"Sites, as a proxy for http: http://127.0.0.1:{services.ports['web']}")
        print("gateway.json for Pharos:")
        print(json.dumps(gateway_config(company, args.mailbox), indent=2), flush=True)
        try:
            while True:
                time.sleep(3600)
        except KeyboardInterrupt:
            return 0


def main() -> int:
    """Run one command."""
    args = _arguments()
    try:
        import pharos_guard  # noqa: F401
    except ImportError:
        sys.path.append(str(REPOSITORY / "sdk/python/src"))  # straight from the repository
    from .loopback import only_loopback

    only_loopback()
    try:
        return {"reset": _reset, "serve": _serve, "run": _run}[args.command](args)
    except (RuntimeError, ValueError) as problem:  # these are for the person
        print(f"It did not work: {problem}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
