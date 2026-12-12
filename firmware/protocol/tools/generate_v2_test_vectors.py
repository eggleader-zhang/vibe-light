#!/usr/bin/env python3
"""Generate shared Schema v2 vectors; v1 framing/fixtures remain unchanged."""
import argparse
import json
import zlib
from pathlib import Path
from generate_test_vectors import ROOT, canonical_bytes, begin_frame, chunk_frames, commit_frame


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--android-resources', type=Path)
    args = parser.parse_args()
    source = json.loads((ROOT / 'fixtures/valid-generic-v2.source.json').read_text())
    payload = canonical_bytes(source)
    assert len(payload) <= 16384 and source['schemaVersion'] == 2
    crc = zlib.crc32(payload) & 0xffffffff
    cases = []
    for size in (64, 8):
        chunks = chunk_frames(payload, size)
        cases.append(dict(chunkPayloadSize=size, chunkCount=len(chunks),
                          beginHex=begin_frame(source['snapshotId'], len(payload), crc, 2, size).hex(),
                          firstChunkHex=chunks[0].hex(), lastChunkHex=chunks[-1].hex(),
                          commitHex=commit_frame(len(chunks), crc).hex()))
    vectors = json.dumps(dict(protocolVersion=1, schemaVersion=2, payloadLength=len(payload),
                             payloadCrc32=crc, cases=cases), indent=2) + '\n'
    (ROOT / 'fixtures/valid-generic-v2.wire.json').write_bytes(payload)
    (ROOT / 'test-vectors/v2-transfer-vectors.json').write_text(vectors)
    if args.android_resources:
        args.android_resources.mkdir(parents=True, exist_ok=True)
        (args.android_resources / 'valid-generic-v2.wire.json').write_bytes(payload)
        (args.android_resources / 'v2-transfer-vectors.json').write_text(vectors)
    print(f'Schema v2: {len(payload)} bytes, CRC32={crc:08x}')


if __name__ == '__main__':
    main()
