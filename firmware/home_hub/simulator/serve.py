#!/usr/bin/env python3
"""Loopback-only controls and framebuffer viewer for the native LVGL preview."""
import argparse
import atexit
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import signal
import subprocess
import threading
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parent
HUB = ROOT.parent


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--port', type=int, default=8876)
    parser.add_argument('--headless', action='store_true')
    parser.add_argument('--scenario', default='mixed', choices=['mixed', 'limited', 'auth', 'stale', 'stress', 'empty'])
    parser.add_argument('--binary', type=Path, default=HUB / 'build/simulator/home_hub_simulator')
    args = parser.parse_args()
    runtime = HUB / 'build/simulator-runtime'
    runtime.mkdir(parents=True, exist_ok=True, mode=0o700)
    runtime.chmod(0o700)
    for filename in ('frame.png', 'state.json'):
        (runtime / filename).unlink(missing_ok=True)
    command = [str(args.binary.resolve()), '--runtime', str(runtime), '--scenario', args.scenario]
    if args.headless:
        command.append('--headless')
    log = (runtime / 'native.log').open('ab', buffering=0)
    process = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=log, stderr=log)
    write_lock = threading.Lock()

    def stop():
        if process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=3)
            except subprocess.TimeoutExpired:
                process.kill()
        log.close()
    atexit.register(stop)

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def reply(self, body, content_type, code=200, extra=None):
            self.send_response(code)
            self.send_header('Content-Type', content_type)
            self.send_header('Cache-Control', 'no-store')
            self.send_header('X-Content-Type-Options', 'nosniff')
            self.send_header('Content-Length', str(len(body)))
            for key, value in (extra or {}).items():
                self.send_header(key, value)
            self.end_headers()
            try:
                self.wfile.write(body)
            except (BrokenPipeError, ConnectionResetError):
                pass

        def do_GET(self):
            path = urlsplit(self.path).path
            if path == '/':
                return self.reply((ROOT / 'web/index.html').read_bytes(), 'text/html; charset=utf-8')
            if path in ('/app.js', '/style.css'):
                kind = 'text/javascript' if path.endswith('.js') else 'text/css'
                return self.reply((ROOT / 'web' / path[1:]).read_bytes(), kind + '; charset=utf-8')
            if path == '/api/state':
                state = json.loads((runtime / 'state.json').read_text()) if (runtime / 'state.json').exists() else {}
                state['running'] = process.poll() is None
                return self.reply(json.dumps(state).encode(), 'application/json')
            if path in ('/frame.png', '/screenshot.png'):
                if not (runtime / 'frame.png').exists():
                    return self.reply(b'Preview is starting', 'text/plain', 503)
                extra = {'Content-Disposition': 'attachment; filename="home-hub-preview.png"'} if path.startswith('/screenshot') else None
                return self.reply((runtime / 'frame.png').read_bytes(), 'image/png', extra=extra)
            return self.reply(b'Not found', 'text/plain', 404)

        def do_POST(self):
            if urlsplit(self.path).path != '/api/command':
                return self.reply(b'Not found', 'text/plain', 404)
            origin = self.headers.get('Origin')
            if origin and origin not in (f'http://127.0.0.1:{server.server_port}', f'http://localhost:{server.server_port}'):
                return self.reply(b'Origin not allowed', 'text/plain', 403)
            try:
                size = int(self.headers.get('Content-Length', 0))
                if not 0 < size <= 2048:
                    raise ValueError('Invalid command size')
                value = json.loads(self.rfile.read(size))
                if not isinstance(value, dict) or value.get('type') not in ('pointer', 'wheel', 'scenario', 'key', 'page', 'outcome', 'cloud'):
                    raise ValueError('Invalid command')
                with write_lock:
                    if process.poll() is not None:
                        return self.reply(b'{"error":"Preview closed"}', 'application/json', 503)
                    process.stdin.write((json.dumps(value, separators=(',', ':')) + '\n').encode())
                    process.stdin.flush()
                return self.reply(b'{"accepted":true}', 'application/json', 202)
            except (ValueError, json.JSONDecodeError, BrokenPipeError):
                return self.reply(b'{"error":"Invalid command"}', 'application/json', 400)

    server = ThreadingHTTPServer(('127.0.0.1', args.port), Handler)
    url = f'http://127.0.0.1:{server.server_port}'
    (runtime / 'server.json').write_text(json.dumps(dict(url=url, serverPid=os.getpid(), nativePid=process.pid)))
    print(f'Home Hub preview: {url}', flush=True)
    def interrupted(*_):
        raise KeyboardInterrupt

    signal.signal(signal.SIGTERM, interrupted)
    try:
        server.serve_forever(poll_interval=0.2)
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()
        stop()


if __name__ == '__main__':
    main()
