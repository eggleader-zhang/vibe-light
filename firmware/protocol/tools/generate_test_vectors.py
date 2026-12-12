#!/usr/bin/env python3
"""Generate deterministic JSON wire payloads and BLE v1 test vectors."""

from __future__ import annotations

import json
import re
import struct
import zlib
from pathlib import Path
from typing import Any


PROTOCOL_VERSION = 1
SCHEMA_VERSION = 1
MAGIC = 0xA1
MAX_SNAPSHOT_BYTES = 16_384
TRANSFER_ID = 0x10203040

OP_BEGIN = 0x01
OP_CHUNK = 0x02
OP_COMMIT = 0x03

ROOT = Path(__file__).resolve().parents[1]
FIXTURES = ROOT / "fixtures"
VECTORS = ROOT / "test-vectors"
SOURCE = FIXTURES / "valid-three-providers.source.json"

ID_RE = re.compile(r"^[a-z0-9]+(?:[._-][a-z0-9]+)*$")
STATUS_NAMES = {
    "READY": 0x00,
    "RECEIVING": 0x01,
    "COMMITTED": 0x02,
    "BUSY": 0x03,
    "INVALID_PROTOCOL_VERSION": 0x04,
    "INVALID_SCHEMA_VERSION": 0x05,
    "TOO_LARGE": 0x06,
    "CRC_MISMATCH": 0x07,
    "MISSING_CHUNK": 0x08,
    "OUT_OF_ORDER": 0x09,
    "PARSE_ERROR": 0x0A,
    "STORAGE_ERROR": 0x0B,
    "AUTH_REQUIRED": 0x0C,
    "TIMEOUT": 0x0D,
    "LENGTH_MISMATCH": 0x0E,
}


def canonical_bytes(value: Any) -> bytes:
    return json.dumps(
        value,
        ensure_ascii=False,
        separators=(",", ":"),
        sort_keys=False,
    ).encode("utf-8")


def require(condition: bool, message: str) -> None:
    if not condition:
        raise ValueError(message)


def validate_text(value: Any, path: str, maximum: int, identifier: bool = False) -> None:
    require(isinstance(value, str) and value, f"{path} must be a non-empty string")
    require(len(value.encode("utf-8")) <= maximum, f"{path} exceeds {maximum} UTF-8 bytes")
    if identifier:
        require(ID_RE.fullmatch(value) is not None, f"{path} is not a valid identifier")


def validate_v1(snapshot: Any) -> None:
    require(isinstance(snapshot, dict), "snapshot must be an object")
    require(snapshot.get("schemaVersion") == SCHEMA_VERSION, "schemaVersion must be 1")
    require(isinstance(snapshot.get("snapshotId"), int), "snapshotId must be an integer")
    require(0 <= snapshot["snapshotId"] <= 0xFFFFFFFF, "snapshotId is outside uint32")
    require(isinstance(snapshot.get("generatedAt"), int), "generatedAt must be an integer")
    subscriptions = snapshot.get("subscriptions")
    require(isinstance(subscriptions, list), "subscriptions must be an array")
    require(len(subscriptions) <= 16, "too many subscriptions")

    for sub_index, subscription in enumerate(subscriptions):
        path = f"subscriptions[{sub_index}]"
        require(isinstance(subscription, dict), f"{path} must be an object")
        validate_text(subscription.get("providerId"), f"{path}.providerId", 40, True)
        validate_text(subscription.get("accountId"), f"{path}.accountId", 40, True)
        validate_text(subscription.get("name"), f"{path}.name", 48)
        require(subscription.get("status") in {"ok", "stale", "auth_required", "rate_limited", "error"}, f"{path}.status is invalid")
        require(subscription.get("source") in {"official_api", "vendor_client_protocol", "derived", "manual", "demo"}, f"{path}.source is invalid")
        require(isinstance(subscription.get("lastUpdatedAt"), int), f"{path}.lastUpdatedAt must be an integer")
        if "message" in subscription:
            validate_text(subscription["message"], f"{path}.message", 96)
        limits = subscription.get("limits")
        require(isinstance(limits, list), f"{path}.limits must be an array")
        require(len(limits) <= 8, f"{path} has too many limits")

        for limit_index, limit in enumerate(limits):
            limit_path = f"{path}.limits[{limit_index}]"
            require(isinstance(limit, dict), f"{limit_path} must be an object")
            validate_text(limit.get("windowId"), f"{limit_path}.windowId", 40, True)
            validate_text(limit.get("label"), f"{limit_path}.label", 48)
            validate_text(limit.get("windowKind"), f"{limit_path}.windowKind", 24)
            validate_text(limit.get("unit"), f"{limit_path}.unit", 16)
            require(limit.get("status") in {"ok", "stale", "auth_required", "rate_limited", "error"}, f"{limit_path}.status is invalid")
            require(any(key in limit for key in ("used", "remaining", "percentRemainingBp")), f"{limit_path} has no displayable value")
            if "percentRemainingBp" in limit:
                require(0 <= limit["percentRemainingBp"] <= 10_000, f"{limit_path}.percentRemainingBp is invalid")

    payload = canonical_bytes(snapshot)
    require(len(payload) <= MAX_SNAPSHOT_BYTES, "canonical snapshot exceeds protocol limit")


def begin_frame(snapshot_id: int, total_length: int, crc32: int, schema_version: int, chunk_size: int) -> bytes:
    return struct.pack(
        "<BBBBIIIIHH",
        MAGIC,
        PROTOCOL_VERSION,
        OP_BEGIN,
        0,
        TRANSFER_ID,
        snapshot_id,
        total_length,
        crc32,
        schema_version,
        chunk_size,
    )


def chunk_frames(payload: bytes, chunk_size: int) -> list[bytes]:
    frames: list[bytes] = []
    for sequence, offset in enumerate(range(0, len(payload), chunk_size)):
        data = payload[offset : offset + chunk_size]
        frames.append(
            struct.pack(
                "<BBBBIHH",
                MAGIC,
                PROTOCOL_VERSION,
                OP_CHUNK,
                0,
                TRANSFER_ID,
                sequence,
                len(data),
            )
            + data
        )
    return frames


def commit_frame(chunk_count: int, crc32: int) -> bytes:
    return struct.pack(
        "<BBBBIHHI",
        MAGIC,
        PROTOCOL_VERSION,
        OP_COMMIT,
        0,
        TRANSFER_ID,
        chunk_count,
        0,
        crc32,
    )


def hex_frames(frames: list[bytes]) -> list[str]:
    return [frame.hex() for frame in frames]


def status(name: str) -> dict[str, Any]:
    return {"name": name, "code": STATUS_NAMES[name]}


def transfer_case(name: str, snapshot: dict[str, Any], payload: bytes, chunk_size: int) -> dict[str, Any]:
    crc = zlib.crc32(payload) & 0xFFFFFFFF
    chunks = chunk_frames(payload, chunk_size)
    return {
        "name": name,
        "payloadFile": "fixtures/valid-three-providers.wire.json",
        "payloadLength": len(payload),
        "payloadCrc32": f"0x{crc:08x}",
        "chunkPayloadSize": chunk_size,
        "chunkCount": len(chunks),
        "beginHex": begin_frame(snapshot["snapshotId"], len(payload), crc, snapshot["schemaVersion"], chunk_size).hex(),
        "chunkHex": hex_frames(chunks),
        "commitHex": commit_frame(len(chunks), crc).hex(),
        "expectedStatus": status("COMMITTED"),
    }


def main() -> None:
    source = json.loads(SOURCE.read_text(encoding="utf-8"))
    validate_v1(source)
    payload = canonical_bytes(source)
    crc = zlib.crc32(payload) & 0xFFFFFFFF

    wire_path = FIXTURES / "valid-three-providers.wire.json"
    wire_path.write_bytes(payload)

    unknown = dict(source)
    unknown["schemaVersion"] = 99
    unknown_payload = canonical_bytes(unknown)
    (FIXTURES / "unknown-schema-version.wire.json").write_bytes(unknown_payload)

    chunks_64 = chunk_frames(payload, 64)
    bad_crc = crc ^ 0x00000001
    unknown_crc = zlib.crc32(unknown_payload) & 0xFFFFFFFF

    vectors = {
        "protocolVersion": PROTOCOL_VERSION,
        "schemaVersion": SCHEMA_VERSION,
        "byteOrder": "little-endian",
        "crc": "CRC-32/ISO-HDLC (zlib.crc32)",
        "transferId": f"0x{TRANSFER_ID:08x}",
        "cases": [
            transfer_case("valid_chunk64", source, payload, 64),
            transfer_case("valid_mtu23", source, payload, 8),
            {
                "name": "crc_mismatch",
                "payloadFile": "fixtures/valid-three-providers.wire.json",
                "payloadLength": len(payload),
                "actualCrc32": f"0x{crc:08x}",
                "declaredCrc32": f"0x{bad_crc:08x}",
                "chunkPayloadSize": 64,
                "chunkCount": len(chunks_64),
                "beginHex": begin_frame(source["snapshotId"], len(payload), bad_crc, SCHEMA_VERSION, 64).hex(),
                "chunkHex": hex_frames(chunks_64),
                "commitHex": commit_frame(len(chunks_64), bad_crc).hex(),
                "expectedStatus": status("CRC_MISMATCH"),
            },
            {
                "name": "missing_last_chunk",
                "payloadFile": "fixtures/valid-three-providers.wire.json",
                "payloadLength": len(payload),
                "payloadCrc32": f"0x{crc:08x}",
                "chunkPayloadSize": 64,
                "declaredChunkCount": len(chunks_64),
                "sentChunkCount": len(chunks_64) - 1,
                "beginHex": begin_frame(source["snapshotId"], len(payload), crc, SCHEMA_VERSION, 64).hex(),
                "chunkHex": hex_frames(chunks_64[:-1]),
                "commitHex": commit_frame(len(chunks_64), crc).hex(),
                "expectedStatus": status("MISSING_CHUNK"),
            },
            {
                "name": "unknown_schema_version",
                "payloadFile": "fixtures/unknown-schema-version.wire.json",
                "payloadLength": len(unknown_payload),
                "payloadCrc32": f"0x{unknown_crc:08x}",
                "beginHex": begin_frame(source["snapshotId"], len(unknown_payload), unknown_crc, 99, 64).hex(),
                "expectedStatus": status("INVALID_SCHEMA_VERSION"),
            },
            {
                "name": "oversized_begin",
                "declaredPayloadLength": MAX_SNAPSHOT_BYTES + 1,
                "beginHex": begin_frame(source["snapshotId"], MAX_SNAPSHOT_BYTES + 1, 0, SCHEMA_VERSION, 64).hex(),
                "expectedStatus": status("TOO_LARGE"),
            },
        ],
    }

    VECTORS.mkdir(parents=True, exist_ok=True)
    vector_path = VECTORS / "v1-transfer-vectors.json"
    vector_path.write_text(
        json.dumps(vectors, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )

    print(f"validated: {SOURCE.relative_to(ROOT)}")
    print(f"wire bytes: {len(payload)}")
    print(f"wire crc32: 0x{crc:08x}")
    print(f"generated: {wire_path.relative_to(ROOT)}")
    print(f"generated: {vector_path.relative_to(ROOT)}")


if __name__ == "__main__":
    main()
