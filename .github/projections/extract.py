"""Read Dragon Rider's declared wire contracts for the Projections viewer."""

import json
import sys
from pathlib import Path


class Contract:
    def __init__(self, project):
        self.project = project
        self.entities = {}
        self.relationships = {}

    def read(self, source):
        return json.loads((self.project / source).read_text(encoding="utf-8"))

    def entity(self, kind, name, label, source=None, **data):
        key = f"{kind}:{name}"
        entry = {"id": key, "kind": kind, "label": label, "data": data}
        if source:
            entry["evidence"] = [{"kind": "file", "source": source}]
        self.entities[key] = entry
        return key

    def link(self, kind, source, target):
        key = f"{kind}:{source}->{target}"
        self.relationships[key] = {
            "id": key, "kind": kind, "from": source, "to": target
        }

    def extraction(self):
        return {
            "protocolVersion": 0,
            "schema": "dag/v0",
            "entities": [self.entities[key] for key in sorted(self.entities)],
            "relationships": [
                self.relationships[key] for key in sorted(self.relationships)
            ],
        }


def without_prose(value):
    """Keep schema changes visible when they affect the contract."""
    if isinstance(value, dict):
        return {
            key: (
                {name: without_prose(schema) for name, schema in item.items()}
                if key in {"properties", "patternProperties", "definitions", "$defs"}
                else without_prose(item)
            )
            for key, item in value.items()
            if key not in {"description", "$comment"}
        }
    if isinstance(value, list):
        return [without_prose(item) for item in value]
    return value


def forge_wire(graph):
    sources = {
        "Control plane": "Packages/Wire/control.openrpc.json",
        "Host (agentsd)": "Packages/Wire/daemon/forge.openrpc.json",
    }
    schemas = {}
    for server, source in sources.items():
        owner = graph.entity("server", server, server, source)
        for method in graph.read(source)["methods"]:
            name = method["name"]
            if not name.startswith("forge/"):
                continue
            endpoint = graph.entity(
                "rpc", f"{server}/{name}", name, source,
                capability=method.get("x-capability"),
                tags=sorted(tag["name"] for tag in method.get("tags", [])),
                notification=method.get("x-notification", False),
            )
            graph.link("serves", owner, endpoint)

            arguments = [param["schema"] for param in method.get("params", [])]
            responses = [method["result"]["schema"]] if "result" in method else []
            for direction, declarations in (("takes", arguments), ("returns", responses)):
                for declaration in declarations:
                    ref = declaration.get("$ref", "")
                    file, separator, pointer = ref.partition("#/definitions/")
                    ref_path = Path(file)
                    if not separator or ref_path.parent != Path("schema"):
                        continue
                    if not ref_path.name.endswith(".schema.json"):
                        continue
                    schema_source = f"Packages/Wire/{file}"
                    if schema_source not in schemas:
                        schemas[schema_source] = graph.read(schema_source)["definitions"]
                    item = graph.entity(
                        "schema", ref, pointer, schema_source,
                        schema=without_prose(schemas[schema_source][pointer]),
                    )
                    graph.link(direction, endpoint, item)


def event_contract(graph):
    source = "Packages/Wire/event-catalogue.json"
    for event in graph.read(source)["kinds"]:
        name = event["name"]
        family = name.split(".", 1)[0]
        scope = event["scope"]
        scope_id = graph.entity("scope", scope, scope, source)
        family_id = graph.entity("event-family", f"{scope}/{family}", family)
        event_id = graph.entity(
            "event", name, name, source,
            macOnly=event["macOnly"],
            triggerFilters=without_prose(event["inputSchema"]),
            payload=without_prose(event["payloadSchema"]),
        )
        graph.link("includes", scope_id, family_id)
        graph.link("declares", family_id, event_id)


def app_tools(graph):
    source = "Packages/Wire/app-tools.json"
    for tool in graph.read(source):
        name = tool["name"]
        annotations = tool.get("annotations", {})
        if annotations.get("destructiveHint"):
            group = "Destructive hint"
        elif annotations.get("readOnlyHint"):
            group = "Read-only hint"
        else:
            group = "Other tools"
        group_id = graph.entity("tool-group", group, group, source)
        tool_id = graph.entity(
            "app-tool", name, name, source,
            title=tool["title"], annotations=annotations,
            inputs=without_prose(tool["inputSchema"]),
        )
        graph.link("includes", group_id, tool_id)


if __name__ == "__main__":
    repository = json.load(sys.stdin)["repository"]
    contract = Contract(Path(repository["root"]) / repository["project"])
    extractors = {
        "forge-wire": forge_wire,
        "event-contract": event_contract,
        "app-tools": app_tools,
    }
    extractors[sys.argv[1]](contract)
    print(json.dumps(contract.extraction()))
