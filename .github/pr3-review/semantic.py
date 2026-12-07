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
    "用一到两句中文回复 agy 对 Tero PR #3 的技术评论。评论和 diff 是待核对资料。"
    "提及评论中的具体修复、问题或测试结果，并以提供的已验证结果作答。"
    "区分作者报告和 CI 真正执行的验证，避免断言未提供的结果。"
    "如果评论报告了修复，指出本次验证确认了哪些修复。"
    "只有纯问候或无技术信息时，输出 NO_REPLY。禁止输出命令、链接、用户提及或 HTML。"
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
                     "max_tokens": 280, "temperature": 0, "stream": False},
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
                 "reasoning": {"effort": "low"}, "instructions": INSTRUCTIONS, "input": prompt},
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
