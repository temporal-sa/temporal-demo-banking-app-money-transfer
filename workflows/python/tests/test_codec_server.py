"""The codec server the Temporal UI calls to decrypt payloads."""

from __future__ import annotations

from aiohttp.test_utils import TestClient, TestServer

from banking_workflows.codec_server import build_codec_server


async def test_encode_then_decode_returns_the_payload() -> None:
    payloads = {"payloads": [{"metadata": {"encoding": "anNvbi9wbGFpbg=="}, "data": "IjEyMyI="}]}
    async with TestClient(TestServer(build_codec_server())) as client:
        encoded = await client.post("/encode", json=payloads)
        assert encoded.status == 200
        body = await encoded.json()
        assert body["payloads"][0]["data"] != payloads["payloads"][0]["data"]

        decoded = await client.post("/decode", json=body)
        assert decoded.status == 200
        assert await decoded.json() == payloads


async def test_wrong_content_type_gets_415() -> None:
    async with TestClient(TestServer(build_codec_server())) as client:
        resp = await client.post("/decode", data="{}", headers={"Content-Type": "text/plain"})
        assert resp.status == 415
