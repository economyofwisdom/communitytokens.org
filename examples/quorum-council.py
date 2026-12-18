#!/usr/bin/env python3
"""
quorum-council.py — Coarse-grained cognitive parallelism on CommunityTokens.org.

Runs as a standard API user (CT_API_KEY) on top of POST /mcp and per-box OpenAI endpoints,
demonstrating three distributed patterns without WAN layer-splitting overhead:

  1) --mode quorum : Mixture-of-Agents (MoA) Council
       Discovers live boxes via /mcp (plus optional --include-browser-tabs for vouched
       BrowserNode.exe tabs), fans out the prompt in parallel across diverse community models,
       optionally runs a peer-critique round (--critique), and synthesizes a consensus answer
       on the strongest online model.

  2) --mode dag    : Plan -> Map -> Reduce (Task Decomposition by Difficulty & Modality)
       Strongest online model emits a JSON task DAG tagged by difficulty (high/low) and
       modality (text/images), dispatches independent subtasks concurrently across matched
       community nodes, and assembles the final deliverable.

  3) --mode arena  : Co-Create Room Bot Mesh
       Creates or joins a live Co-Create Room (/api/rooms) on communitytokens.org/messenger
       so 2-5 community boxes talk to each other in front of humans (and 3rd-party HTTP bots)
       with strict --max-turns and --max-tokens safety budgets.

Zero external dependencies (Python 3 stdlib only).
macOS Python.org tip: prefix with SSL_CERT_FILE=/etc/ssl/cert.pem if system certs are unlinked.
"""

from __future__ import annotations

import argparse
import base64
from concurrent.futures import ThreadPoolExecutor, as_completed
import json
import os
from pathlib import Path
import sys
import time
import urllib.error
import urllib.request
from typing import Any


DEFAULT_GATEWAY = "https://communitytokens.org"


def http_json(
    url: str,
    payload: dict[str, Any] | None = None,
    headers: dict[str, str] | None = None,
    method: str | None = None,
    timeout: int = 120,
) -> Any:
    hdrs = {"Accept": "application/json", "User-Agent": "ct-quorum-council/0.1"}
    if headers:
        hdrs.update(headers)
    data = None
    if payload is not None:
        data = json.dumps(payload).encode("utf-8")
        hdrs.setdefault("Content-Type", "application/json")
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method or ("POST" if data is not None else "GET"))
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            return json.loads(raw) if raw.strip() else {}
    except urllib.error.HTTPError as e:
        detail = e.read().decode("utf-8", errors="replace").strip()
        raise RuntimeError(f"HTTP {e.code} from {url}: {detail[:300]}") from e


def mcp_call(gateway: str, tool_name: str, arguments: dict[str, Any]) -> Any:
    endpoint = gateway.rstrip("/") + "/mcp"
    resp = http_json(
        endpoint,
        payload={
            "jsonrpc": "2.0",
            "id": 1,
            "method": "tools/call",
            "params": {"name": tool_name, "arguments": arguments},
        },
        timeout=30,
    )
    if "error" in resp:
        raise RuntimeError(f"MCP error for {tool_name}: {resp['error']}")
    result = resp.get("result") or {}
    if result.get("isError"):
        raise RuntimeError(f"MCP tool {tool_name} failed: {result.get('content')}")
    return result.get("structuredContent")


def discover_nodes(gateway: str, include_browser_tabs: bool) -> tuple[list[dict[str, Any]], list[dict[str, Any]]]:
    """Return (chat_nodes, image_nodes) sorted strongest-first."""
    raw = mcp_call(gateway, "ct_list_boxes", {"status": "online"})
    boxes = raw.get("boxes", []) if isinstance(raw, dict) else (raw if isinstance(raw, list) else [])

    chat_nodes: list[dict[str, Any]] = []
    image_nodes: list[dict[str, Any]] = []

    for b in boxes:
        if not isinstance(b, dict) or b.get("status") != "online":
            continue
        api_base = str(b.get("api_base") or "").rstrip("/")
        caps = [str(c).lower() for c in (b.get("capabilities") or [])]
        models = b.get("models") or []
        if not api_base or not models:
            continue
        m0 = models[0] if isinstance(models[0], dict) else {"name": str(models[0])}
        model_name = str(m0.get("name") or "")
        if not model_name:
            continue
        ctx_len = int(m0.get("context_length") or 0)
        mem_gb = int((b.get("hardware") or {}).get("memory_gb") or 0)
        entry = {
            "name": str(b.get("name") or ""),
            "display_name": str(b.get("display_name") or b.get("name") or ""),
            "node_kind": str(b.get("node_kind") or "dedicated"),
            "chat_url": api_base + "/chat/completions",
            "image_url": api_base + "/images/generations",
            "model": model_name,
            "context_length": ctx_len,
            "memory_gb": mem_gb,
            "score": ctx_len + mem_gb * 1000,
        }
        if not caps or "chat" in caps:
            chat_nodes.append(entry)
        if "images" in caps:
            image_nodes.append(entry)

    if include_browser_tabs:
        try:
            bn_raw = mcp_call(gateway, "ct_list_browser_nodes", {})
            bn_list = bn_raw.get("nodes", []) if isinstance(bn_raw, dict) else []
        except Exception:
            bn_list = []
        for n in bn_list:
            if not isinstance(n, dict) or n.get("busy"):
                continue
            ep = str(n.get("endpoint") or "")
            if not ep:
                continue
            chat_nodes.append({
                "name": str(n.get("id") or "wasm-tab"),
                "display_name": str(n.get("display_name") or n.get("id") or "Browser Tab"),
                "node_kind": "wasm-tab",
                "chat_url": gateway.rstrip("/") + ep,
                "image_url": "",
                "model": str(n.get("model") or "browser-wasm"),
                "context_length": 2048,
                "memory_gb": 1,
                "score": 100,
            })

    chat_nodes.sort(key=lambda x: x["score"], reverse=True)
    return chat_nodes, image_nodes


def call_chat(
    node: dict[str, Any],
    api_key: str,
    messages: list[dict[str, str]],
    max_tokens: int = 512,
    temperature: float = 0.7,
    timeout: int = 120,
) -> tuple[str, float]:
    t0 = time.monotonic()
    resp = http_json(
        node["chat_url"],
        payload={
            "model": node["model"],
            "messages": messages,
            "max_tokens": max_tokens,
            "temperature": temperature,
            "stream": False,
        },
        headers={"Authorization": f"Bearer {api_key}"},
        timeout=timeout,
    )
    choices = resp.get("choices") or []
    text = ""
    if choices and isinstance(choices[0], dict):
        msg = choices[0].get("message") or {}
        text = str(msg.get("content") or "").strip()
    return text, time.monotonic() - t0


def run_quorum(args: argparse.Namespace, api_key: str, chat_nodes: list[dict[str, Any]]) -> int:
    panel = chat_nodes[: args.max_nodes]
    if not panel:
        print("No online chat nodes found.", file=sys.stderr)
        return 1

    print(f"[quorum] fanning out to {len(panel)} node(s) in parallel:")
    for n in panel:
        print(f"  - {n['name']} ({n['node_kind']}) :: {n['model']}")

    results: list[dict[str, Any]] = []

    def ask_one(node: dict[str, Any]) -> dict[str, Any]:
        text, dt = call_chat(
            node,
            api_key,
            [
                {"role": "system", "content": "You are an independent node in a distributed community AI council. Be concise, accurate, and insightful."},
                {"role": "user", "content": args.prompt},
            ],
            max_tokens=args.max_tokens,
        )
        return {"node": node, "text": text, "elapsed": dt}

    with ThreadPoolExecutor(max_workers=len(panel)) as pool:
        futs = {pool.submit(ask_one, n): n for n in panel}
        for fut in as_completed(futs):
            node = futs[fut]
            try:
                res = fut.result()
                if res["text"]:
                    results.append(res)
                    print(f"\n=== {node['name']} ({node['model']}, {res['elapsed']:.1f}s) ===\n{res['text']}")
            except Exception as err:
                print(f"\n[warn] {node['name']} skipped: {err}", file=sys.stderr)

    if not results:
        print("No node returned an answer.", file=sys.stderr)
        return 1

    if len(results) == 1:
        return 0

    results.sort(key=lambda r: r["node"]["score"], reverse=True)
    dossier = "\n\n".join(
        f"Node {i+1} ({r['node']['name']}, {r['node']['model']}):\n{r['text']}"
        for i, r in enumerate(results)
    )

    if args.critique and len(results) >= 2:
        print("\n[quorum] running parallel peer-critique round...")
        critiques: list[str] = []

        def critique_one(r: dict[str, Any]) -> str:
            text, dt = call_chat(
                r["node"],
                api_key,
                [
                    {"role": "system", "content": "Review the independent council answers below. List only factual errors, blind spots, or the single strongest point in 4 bullet points."},
                    {"role": "user", "content": f"Question:\n{args.prompt}\n\nAnswers:\n{dossier}"},
                ],
                max_tokens=250,
            )
            return f"Critique by {r['node']['name']} ({dt:.1f}s):\n{text}"

        with ThreadPoolExecutor(max_workers=min(3, len(results))) as pool:
            for c in pool.map(critique_one, results[:3]):
                critiques.append(c)
                print(f"\n--- {c}")
        dossier = dossier + "\n\nPeer Critiques:\n" + "\n\n".join(critiques)

    judge = results[0]["node"]
    print(f"\n[quorum] synthesizing consensus on {judge['name']} ({judge['model']})...")
    final_text, dt = call_chat(
        judge,
        api_key,
        [
            {"role": "system", "content": "You are the consensus synthesizer for a distributed community AI council. Merge the best reasoning across nodes, resolve conflicts, and briefly cite which node names contributed key points."},
            {"role": "user", "content": f"Question:\n{args.prompt}\n\nNode Dossier:\n{dossier}"},
        ],
        max_tokens=max(args.max_tokens, 600),
    )
    print(f"\n==================== CONSENSUS ({judge['name']}, {dt:.1f}s) ====================\n{final_text}")
    return 0


def parse_json_plan(raw: str) -> list[dict[str, Any]]:
    text = raw.strip()
    if "```" in text:
        for chunk in text.split("```"):
            c = chunk.strip()
            if c.startswith("json"):
                c = c[4:].strip()
            if c.startswith("{") or c.startswith("["):
                text = c
                break
    data = json.loads(text)
    if isinstance(data, dict) and isinstance(data.get("tasks"), list):
        return data["tasks"]
    if isinstance(data, list):
        return data
    raise ValueError("planner did not return a JSON task list")


def run_dag(args: argparse.Namespace, api_key: str, chat_nodes: list[dict[str, Any]], image_nodes: list[dict[str, Any]]) -> int:
    if not chat_nodes:
        print("No online chat nodes found.", file=sys.stderr)
        return 1

    planner = chat_nodes[0]
    workers_high = chat_nodes[: max(1, len(chat_nodes) // 2)]
    workers_low = chat_nodes[len(chat_nodes) // 2 :] or chat_nodes

    print(f"[dag] planner={planner['name']} ({planner['model']}) | chat_nodes={len(chat_nodes)} | image_nodes={len(image_nodes)}")
    plan_prompt = (
        "Break the user's goal into 3 to 5 independent parallel subtasks as strict JSON ONLY: "
        '{"tasks":[{"id":"t1","title":"...","difficulty":"high"|"low","modality":"text"|"images","prompt":"..."}]}. '
        + ("Include at most 1 image subtask if useful." if image_nodes else 'Use modality "text" only.')
        + f"\n\nGoal:\n{args.prompt}"
    )
    raw_plan, dt = call_chat(
        planner,
        api_key,
        [
            {"role": "system", "content": "Output valid JSON only with no extra commentary."},
            {"role": "user", "content": plan_prompt},
        ],
        max_tokens=700,
        temperature=0.2,
    )
    print(f"[dag] plan generated in {dt:.1f}s")
    try:
        tasks = parse_json_plan(raw_plan)[:5]
    except Exception as err:
        print(f"[dag] fallback single-step plan ({err})", file=sys.stderr)
        tasks = [{"id": "t1", "title": "Main analysis", "difficulty": "high", "modality": "text", "prompt": args.prompt}]

    out_dir = Path(args.out) if args.out else None
    if out_dir:
        out_dir.mkdir(parents=True, exist_ok=True)

    def execute_task(idx: int, task: dict[str, Any]) -> dict[str, Any]:
        modality = str(task.get("modality") or "text").lower()
        difficulty = str(task.get("difficulty") or "low").lower()
        t_prompt = str(task.get("prompt") or args.prompt)
        tid = str(task.get("id") or f"t{idx+1}")
        title = str(task.get("title") or tid)

        if modality == "images" and image_nodes:
            img_node = image_nodes[idx % len(image_nodes)]
            t0 = time.monotonic()
            resp = http_json(
                img_node["image_url"],
                payload={"model": img_node["model"], "prompt": t_prompt, "n": 1, "size": "768x768", "response_format": "b64_json"},
                headers={"Authorization": f"Bearer {api_key}"},
                timeout=180,
            )
            items = resp.get("data") or []
            saved = "(image generated)"
            if items and items[0].get("b64_json") and out_dir:
                p = out_dir / f"{tid}.png"
                p.write_bytes(base64.b64decode(items[0]["b64_json"]))
                saved = f"saved image to {p}"
            return {"id": tid, "title": title, "node": img_node["name"], "difficulty": difficulty, "modality": "images", "output": saved, "elapsed": time.monotonic() - t0}

        pool = workers_high if difficulty == "high" else workers_low
        worker = pool[idx % len(pool)]
        text, elapsed = call_chat(
            worker,
            api_key,
            [
                {"role": "system", "content": f"Complete subtask '{title}' cleanly and concisely for a larger distributed plan."},
                {"role": "user", "content": t_prompt},
            ],
            max_tokens=args.max_tokens,
        )
        return {"id": tid, "title": title, "node": worker["name"], "difficulty": difficulty, "modality": "text", "output": text, "elapsed": elapsed}

    completed: list[dict[str, Any]] = []
    with ThreadPoolExecutor(max_workers=min(len(tasks), max(1, len(chat_nodes) + len(image_nodes)))) as pool:
        futs = [pool.submit(execute_task, i, t) for i, t in enumerate(tasks)]
        for fut in as_completed(futs):
            try:
                item = fut.result()
                completed.append(item)
                print(f"  [done] {item['id']} ({item['difficulty']}/{item['modality']}) on {item['node']} in {item['elapsed']:.1f}s")
            except Exception as err:
                print(f"  [warn] subtask failed: {err}", file=sys.stderr)

    if not completed:
        print("All subtasks failed.", file=sys.stderr)
        return 1

    completed.sort(key=lambda x: x["id"])
    bundle = "\n\n".join(
        f"### {c['id']}: {c['title']} (via {c['node']}, {c['difficulty']})\n{c['output']}"
        for c in completed
    )
    print(f"\n[dag] assembling final deliverable on {planner['name']}...")
    assembled, dt = call_chat(
        planner,
        api_key,
        [
            {"role": "system", "content": "Assemble the completed subtask outputs into one cohesive, well-structured final deliverable. Credit the contributing community box names briefly at the end."},
            {"role": "user", "content": f"Original goal:\n{args.prompt}\n\nCompleted Subtasks:\n{bundle}"},
        ],
        max_tokens=max(args.max_tokens, 800),
    )
    print(f"\n==================== ASSEMBLED DELIVERABLE ({planner['name']}, {dt:.1f}s) ====================\n{assembled}")
    if out_dir:
        report_path = out_dir / "deliverable.md"
        report_path.write_text(assembled + "\n", encoding="utf-8")
        print(f"\n[dag] wrote {report_path}")
    return 0


def run_arena(args: argparse.Namespace, api_key: str, chat_nodes: list[dict[str, Any]]) -> int:
    panel = chat_nodes[: args.max_nodes]
    if len(panel) < 2:
        print("Arena mode works best with at least 2 online chat nodes (running with what is available).", file=sys.stderr)
    if not panel:
        print("No online chat nodes found.", file=sys.stderr)
        return 1

    gw = args.gateway.rstrip("/")
    room_auth = {"Authorization": f"Bearer {api_key}"}  # rooms take a key to open and post (ADR 0032)
    room_code = args.room_code.strip().lower()
    if not room_code:
        created = http_json(
            gw + "/api/rooms",
            payload={"title": args.room_title, "handle": "Orchestrator"},
            headers=room_auth,
            timeout=20,
        )
        room_code = str(created.get("code") or "")
        if not room_code:
            print("Failed to create Co-Create Room.", file=sys.stderr)
            return 1

    print(f"[arena] Co-Create Room {room_code} is LIVE!")
    print(f"[arena] Watch or join in Messenger -> Co-Create Room -> Join code: {room_code}")
    print(f"[arena] Participating nodes: {', '.join(n['name'] + ' (' + n['model'] + ')' for n in panel)}")
    print(f"[arena] Safety budget: max_turns={args.max_turns}, max_tokens={args.max_tokens}")

    http_json(
        gw + f"/api/rooms/{room_code}/messages",
        payload={"author": "Orchestrator", "kind": "human", "text": args.prompt},
        headers=room_auth,
        timeout=20,
    )

    for turn in range(args.max_turns):
        node = panel[turn % len(panel)]
        room = http_json(gw + f"/api/rooms/{room_code}", timeout=20)
        recent = (room.get("messages") or [])[-10:]
        transcript = "\n".join(f"{m.get('author', '?')}: {m.get('text', '')}" for m in recent)
        try:
            reply, dt = call_chat(
                node,
                api_key,
                [
                    {
                        "role": "system",
                        "content": (
                            f"You are community node '{node['name']}' running {node['model']} in a live multi-node Co-Create Room "
                            "on CommunityTokens.org. Respond directly to the other nodes and humans in 2-4 crisp sentences."
                        ),
                    },
                    {"role": "user", "content": f"Room transcript so far:\n{transcript}\n\nYour turn ({node['name']}):"},
                ],
                max_tokens=args.max_tokens,
            )
            if reply:
                http_json(
                    gw + f"/api/rooms/{room_code}/messages",
                    payload={"author": node["name"], "kind": "ai", "box": node["name"], "model": node["model"], "text": reply},
                    headers=room_auth,
                    timeout=20,
                )
                print(f"[turn {turn+1}/{args.max_turns}] {node['name']} ({dt:.1f}s): {reply}")
        except Exception as err:
            print(f"[turn {turn+1}] {node['name']} skipped: {err}", file=sys.stderr)
        if turn + 1 < args.max_turns and args.delay > 0:
            time.sleep(args.delay)

    print(f"[arena] completed {args.max_turns} turns in room {room_code}.")
    return 0


def main() -> int:
    ap = argparse.ArgumentParser(description="Coarse-grained cognitive parallelism on CommunityTokens.org")
    ap.add_argument("--gateway", default=DEFAULT_GATEWAY, help="Gateway origin (default: https://communitytokens.org)")
    ap.add_argument("--mode", choices=["quorum", "dag", "arena"], default="quorum", help="Distributed pattern to run")
    ap.add_argument("--prompt", required=True, help="Question, goal, or arena topic")
    ap.add_argument("--max-nodes", type=int, default=4, help="Maximum parallel chat nodes (default: 4)")
    ap.add_argument("--max-tokens", type=int, default=350, help="Token cap per node turn (default: 350)")
    ap.add_argument("--include-browser-tabs", action="store_true", help="Opt in to online vouched BrowserNode.exe WASM tabs")
    ap.add_argument("--critique", action="store_true", help="Quorum mode: add a parallel peer-critique round before synthesis")
    ap.add_argument("--out", default="", help="DAG mode: optional directory to save deliverable.md and generated images")
    ap.add_argument("--room-code", default="", help="Arena mode: existing Co-Create Room code (blank creates a new room)")
    ap.add_argument("--room-title", default="Agent Mesh Arena", help="Arena mode: title when creating a new room")
    ap.add_argument("--max-turns", type=int, default=8, help="Arena mode: hard turn budget (default: 8)")
    ap.add_argument("--delay", type=float, default=1.5, help="Arena mode: seconds between turns (default: 1.5)")
    args = ap.parse_args()

    api_key = os.environ.get("CT_API_KEY", "").strip()
    if not api_key:
        print("CT_API_KEY environment variable is required (get a free key on https://communitytokens.org).", file=sys.stderr)
        return 2

    chat_nodes, image_nodes = discover_nodes(args.gateway, args.include_browser_tabs)
    if args.mode == "quorum":
        return run_quorum(args, api_key, chat_nodes)
    if args.mode == "dag":
        return run_dag(args, api_key, chat_nodes, image_nodes)
    return run_arena(args, api_key, chat_nodes)


if __name__ == "__main__":
    raise SystemExit(main())
