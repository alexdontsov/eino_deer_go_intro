"""Local MCP server: web_search + fetch_url without paid API keys."""

from __future__ import annotations

import asyncio
import json
import re
from typing import Any
from urllib.parse import urlparse

import httpx
from bs4 import BeautifulSoup
from ddgs import DDGS
from mcp.server import NotificationOptions, Server
from mcp.server.models import InitializationOptions
import mcp.server.stdio
import mcp.types as types

USER_AGENT = (
    "Mozilla/5.0 (compatible; DeerGoLocalSearch/0.1; +https://github.com/cloudwego/eino-examples)"
)
MAX_FETCH_CHARS = 12_000


class LocalSearchServer:
    def __init__(self) -> None:
        self.server = Server("local-search")

        @self.server.list_tools()
        async def handle_list_tools() -> list[types.Tool]:
            return await self.handle_list_tools()

        @self.server.call_tool()
        async def handle_call_tool(
            name: str, arguments: dict | None
        ) -> list[types.TextContent | types.ImageContent | types.EmbeddedResource]:
            return await self.handle_call_tool(name, arguments)

    async def handle_list_tools(self) -> list[types.Tool]:
        return [
            types.Tool(
                name="web_search",
                description=(
                    "Search the web for information. Returns a list of results with "
                    "title, url and snippet. Prefer this before guessing facts."
                ),
                inputSchema={
                    "type": "object",
                    "properties": {
                        "query": {
                            "type": "string",
                            "description": "Search query",
                        },
                        "max_results": {
                            "type": "integer",
                            "description": "Maximum number of results (1-10)",
                            "default": 5,
                        },
                    },
                    "required": ["query"],
                },
            ),
            types.Tool(
                name="fetch_url",
                description=(
                    "Fetch a web page and return cleaned readable text. "
                    "Use after web_search to read a specific source."
                ),
                inputSchema={
                    "type": "object",
                    "properties": {
                        "url": {
                            "type": "string",
                            "description": "HTTP(S) URL to fetch",
                        },
                        "max_chars": {
                            "type": "integer",
                            "description": "Max characters of text to return",
                            "default": MAX_FETCH_CHARS,
                        },
                    },
                    "required": ["url"],
                },
            ),
        ]

    async def handle_call_tool(
        self, name: str, arguments: dict | None
    ) -> list[types.TextContent | types.ImageContent | types.EmbeddedResource]:
        args = arguments or {}
        if name == "web_search":
            return [types.TextContent(type="text", text=await self._web_search(args))]
        if name == "fetch_url":
            return [types.TextContent(type="text", text=await self._fetch_url(args))]
        raise ValueError(f"Unknown tool: {name}")

    async def _web_search(self, args: dict[str, Any]) -> str:
        query = (args.get("query") or "").strip()
        if not query:
            raise ValueError("Missing query")
        max_results = int(args.get("max_results") or 5)
        max_results = max(1, min(max_results, 10))

        def _search() -> list[dict[str, str]]:
            results: list[dict[str, str]] = []
            with DDGS() as ddgs:
                for item in ddgs.text(query, max_results=max_results):
                    results.append(
                        {
                            "title": item.get("title") or "",
                            "url": item.get("href") or item.get("url") or "",
                            "snippet": item.get("body") or item.get("snippet") or "",
                        }
                    )
            return results

        try:
            results = await asyncio.to_thread(_search)
        except Exception as exc:  # noqa: BLE001
            return json.dumps({"error": str(exc), "query": query}, ensure_ascii=False)

        return json.dumps({"query": query, "results": results}, ensure_ascii=False, indent=2)

    async def _fetch_url(self, args: dict[str, Any]) -> str:
        url = (args.get("url") or "").strip()
        if not url:
            raise ValueError("Missing url")
        parsed = urlparse(url)
        if parsed.scheme not in {"http", "https"}:
            raise ValueError("Only http/https URLs are allowed")

        max_chars = int(args.get("max_chars") or MAX_FETCH_CHARS)
        max_chars = max(500, min(max_chars, 50_000))

        async with httpx.AsyncClient(
            follow_redirects=True,
            timeout=30.0,
            headers={"User-Agent": USER_AGENT},
        ) as client:
            resp = await client.get(url)
            resp.raise_for_status()
            final_url = str(resp.url)
            status = resp.status_code
            content_type = resp.headers.get("content-type", "")
            raw_html = resp.text
            if "html" not in content_type and "text" not in content_type and content_type:
                return json.dumps(
                    {
                        "url": final_url,
                        "status": status,
                        "content_type": content_type,
                        "text": f"Non-text content ({content_type}), body length={len(resp.content)}",
                    },
                    ensure_ascii=False,
                )
            title = self._extract_title(raw_html)
            text = self._html_to_text(raw_html)

        if len(text) > max_chars:
            text = text[:max_chars] + "\n...[truncated]"

        return json.dumps(
            {
                "url": final_url,
                "status": status,
                "title": title,
                "text": text,
            },
            ensure_ascii=False,
            indent=2,
        )

    @staticmethod
    def _extract_title(html: str) -> str:
        soup = BeautifulSoup(html, "html.parser")
        if soup.title and soup.title.string:
            return soup.title.string.strip()
        return ""

    @staticmethod
    def _html_to_text(html: str) -> str:
        soup = BeautifulSoup(html, "html.parser")
        for tag in soup(["script", "style", "noscript", "svg", "iframe"]):
            tag.decompose()
        text = soup.get_text(separator="\n")
        text = re.sub(r"\n{3,}", "\n\n", text)
        text = re.sub(r"[ \t]+\n", "\n", text)
        return text.strip()

    async def run(self) -> None:
        async with mcp.server.stdio.stdio_server() as (read_stream, write_stream):
            await self.server.run(
                read_stream,
                write_stream,
                InitializationOptions(
                    server_name="local-search",
                    server_version="0.1.0",
                    capabilities=self.server.get_capabilities(
                        notification_options=NotificationOptions(),
                        experimental_capabilities={},
                    ),
                ),
            )


async def main() -> None:
    await LocalSearchServer().run()


if __name__ == "__main__":
    asyncio.run(main())
