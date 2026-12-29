"""Generate the C lookup table from Morph's model window catalog."""
import json
import sys
import yaml

with open(sys.argv[1], encoding="utf8") as f:
    for model in yaml.safe_load(f)["models"]:
        for name in [model["model"], *model.get("aliases", [])]:
            print("{%s,%s,%d}," % (json.dumps(model["provider"]), json.dumps(name),
                                   model["context_window_tokens"]))
