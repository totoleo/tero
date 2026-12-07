"""Generate a bounded technical reply using OpenAI or a model on the runner."""

import hashlib
import json
import os
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path


LLAMA_URL = (
    "https://github.com/ggml-org/llama.cpp/releases/download/b13042/llama-b13042-bin-ubuntu-x64.tar.gz"
)
LLAMA_SHA = "1eaa3df9e3d090040487660e149910f73cadd24a3ec8cc80f95899e55441c536"
MODEL_URL = (
    "https://huggingface.co/bartowski/Qwen_Qwen3-4B-Instruct-2507-GGUF/resolve/main/"
    "Qwen_Qwen3-4B-Instruct-2507-Q4_K_M.gguf"
)
MODEL_SHA = "2fde00ce69dd4899c70d020845e2638353015bba0fdf161b3eb965f2bca4464e"

INSTRUCTIONS = (
    "读取作者技术评论和提交片段，找出该评论讨论的回归。输出 JSON 对象，"
    "字段 topics 是数组，只可取 overlap（重叠切片）, nan（NaN Map）, "
    "duplicate_map（重复 Map 字段）, allocs（分配断言）。只选原评论明确涉及的项。"
    "字段 other 是数组，可逐字引用原评论中至多两处需要额外实验的技术点，每处不超过 36 字。"
    "例如：{\"topics\":[\"overlap\",\"nan\"],\"other\":[\"ARM64 Go 1.27\"]}。"
    "无关评论对应两个空数组。禁止输出结论、命令、Markdown 或 JSON 以外文字。"
)


def json_request(url, payload, key=None, timeout=45):
    headers = {"Content-Type": "application/json"}
    if key:
        headers["Authorization"] = f"Bearer {key}"
    request = urllib.request.Request(url, data=json.dumps(payload).encode(), headers=headers)
    with urllib.request.urlopen(request, timeout=timeout) as response:
        return json.load(response)


def download(url, path, digest):
    subprocess.run(
        ["curl", "-fsSL", "--retry", "2", "--max-time", "150", "-o", str(path), url], check=True,
    )
    with path.open("rb") as file:
        if hashlib.file_digest(file, "sha256").hexdigest() != digest:
            raise ValueError(f"checksum mismatch for {path.name}")


def local_answer(prompt):
    with tempfile.TemporaryDirectory(prefix="tero-model-") as directory:
        root = Path(directory)
        archive, model = root / "llama.tar.gz", root / "model.gguf"
        download(LLAMA_URL, archive, LLAMA_SHA)
        download(MODEL_URL, model, MODEL_SHA)
        subprocess.run(["tar", "-xzf", str(archive), "-C", directory], check=True)
        server = next(root.rglob("llama-server"))
        url = "http://127.0.0.1:8087"
        env = {"PATH": os.environ["PATH"], "LD_LIBRARY_PATH": str(server.parent)}
        with (root / "server.log").open("w") as log, subprocess.Popen(
            [str(server), "--model", str(model), "--host", "127.0.0.1", "--port", "8087",
             "--ctx-size", "8192", "--parallel", "1", "--threads", "4", "--n-gpu-layers", "0"],
            stdout=log, stderr=subprocess.STDOUT, env=env,
        ) as process:
            try:
                for _ in range(45):
                    if process.poll() is not None:
                        raise RuntimeError((root / "server.log").read_text()[-2000:])
                    try:
                        with urllib.request.urlopen(f"{url}/health", timeout=2) as health:
                            if json.load(health).get("status") == "ok":
                                break
                    except urllib.error.URLError:
                        pass
                    time.sleep(1)
                else:
                    raise TimeoutError("local model health check timed out")
                result = json_request(
                    f"{url}/v1/chat/completions",
                    {"messages": [{"role": "system", "content": INSTRUCTIONS},
                                  {"role": "user", "content": prompt}],
                     "max_tokens": 130, "temperature": 0, "stream": False,
                     "response_format": {"type": "json_object"}},
                    timeout=180,
                )
                return result["choices"][0]["message"]["content"]
            finally:
                if process.poll() is None:
                    process.kill()


def generate_reply(evidence):
    prompt = json.dumps(evidence, ensure_ascii=False)
    key = os.getenv("OPENAI_API_KEY")
    if key:
        try:
            result = json_request(
                "https://api.openai.com/v1/responses",
                {"model": "gpt-5-mini", "store": False, "max_output_tokens": 900,
                 "reasoning": {"effort": "low"}, "instructions": INSTRUCTIONS, "input": prompt,
                 "text": {"format": {"type": "json_object"}}},
                key=key,
            )
            answer = "\n".join(
                item["text"]
                for message in result.get("output", [])
                for item in message.get("content", [])
                if item["type"] == "output_text"
            )
            if answer.strip():
                return "OpenAI", answer
        except (urllib.error.URLError, TimeoutError, ValueError):
            print("OpenAI unavailable. Running the model on the runner.")
    return "Qwen3-4B", local_answer(prompt)
