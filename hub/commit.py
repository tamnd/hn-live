# /// script
# requires-python = ">=3.10"
# dependencies = ["huggingface_hub>=2.9,<3", "hf-xet>=1.8"]
# ///
"""Make one commit to a Hugging Face dataset.

Reads {"repo", "endpoint", "message", "ops"} as JSON from stdin and prints
{"url"} or {"error", "retry_after"}. The token comes from HF_TOKEN. hn-live
embeds this file, see commit.go.
"""

import json
import sys

from huggingface_hub import CommitOperationAdd, CommitOperationDelete, HfApi
from huggingface_hub.errors import HfHubHTTPError


def operation(op):
    if "local" in op:
        return CommitOperationAdd(path_in_repo=op["path"], path_or_fileobj=op["local"])
    return CommitOperationDelete(path_in_repo=op["path"])


def commit(request):
    info = HfApi(endpoint=request["endpoint"]).create_commit(
        repo_id=request["repo"],
        repo_type="dataset",
        operations=[operation(op) for op in request["ops"]],
        commit_message=request["message"],
    )
    return {"url": info.commit_url}


def main():
    try:
        result = commit(json.load(sys.stdin))
    except HfHubHTTPError as e:
        result = {"error": str(e)}
        if e.response is not None and e.response.status_code == 429:
            wait = e.response.headers.get("Retry-After", "")
            result["rate_limited"] = True
            result["retry_after"] = int(wait) if wait.isdigit() else 0
    except Exception as e:
        result = {"error": f"{type(e).__name__}: {e}"}
    print(json.dumps(result))


if __name__ == "__main__":
    main()
