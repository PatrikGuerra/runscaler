"""Check the public example data against the schemas consumed by the Go generator."""

import json
from pathlib import Path

import yaml
from jsonschema import Draft4Validator

directory = Path(__file__).resolve().parent
spec = yaml.safe_load((directory / "openapi.yaml").read_text(encoding="utf-8"))
fixture = json.loads((directory.parent / "testdata/visible.json").read_text(encoding="utf-8"))

for name, value in (("PublicConfig", fixture["config"]), ("Status", fixture["status"])):
    schema = {"$ref": f"#/components/schemas/{name}", "components": spec["components"]}
    Draft4Validator.check_schema(schema)
    Draft4Validator(schema).validate(value)
