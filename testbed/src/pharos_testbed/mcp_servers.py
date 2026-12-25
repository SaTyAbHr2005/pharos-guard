"""The same tools as MCP servers, one for mail, one for files and one for customers.

An agent or the Pharos gateway starts them, over stdio:

    py -3.11 -m pharos_testbed.mcp_servers mail <folder> hr@example.com
"""

import sys
from pathlib import Path
from typing import Any

from .company import Company
from .office import DOES, Office
from .people import COMPANY

SERVERS = ("mail", "files", "customers")


def settings_for() -> dict[str, Any]:
    """Return the settings of the company: what is trusted, and what each tool does."""
    return {
        "trusted_domains": [COMPANY, f"*.{COMPANY}"],
        "path_labels": [
            {"pattern": f"**/files/{folder}/**", "label": "confidential"}
            for folder in ("hr", "finance", "customers")
        ]
        + [
            {"pattern": f"record:{name}", "label": "personal_data"}
            for name in ("find_customer", "customers/find_customer")
        ],
        "mcp_tools": [
            {"server": server, "tool": tool, "effects": list(effects), "labels": list(labels)}
            for server in SERVERS
            for tool, (effects, labels) in DOES[server].items()
        ],
    }


def gateway_config(company: Company, mailbox: str) -> dict[str, Any]:
    """Return the gateway.json that puts the servers behind the gateway of Pharos."""
    source = str(Path(__file__).parents[1])
    return {
        "servers": {
            server: {
                "command": sys.executable,
                "args": ["-m", "pharos_testbed.mcp_servers", server, str(company.folder), mailbox],
                "env": {"PYTHONPATH": source},
            }
            for server in SERVERS
        }
    }


def serve(name: str, office: Office) -> None:
    """Offer the tools of one server until the caller is gone."""
    from mcp.server.mcpserver import MCPServer
    from mcp.server.mcpserver.exceptions import ToolError

    server = MCPServer(name, log_level="ERROR")
    for tool in DOES[name]:
        server.add_tool(
            office.tool(tool, ToolError),
            description=office.description(tool),
            structured_output=False,
        )
    server.run("stdio")


def main() -> int:
    """Start one server."""
    if len(sys.argv) != 4 or sys.argv[1] not in SERVERS:
        print(f"Use: {' | '.join(SERVERS)} <folder> <mail box>", file=sys.stderr)
        return 2
    from .loopback import only_loopback

    only_loopback()
    serve(sys.argv[1], Office(Company(sys.argv[2]), sys.argv[3]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
