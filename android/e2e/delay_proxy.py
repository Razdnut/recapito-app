#!/usr/bin/env python3
"""TCP proxy for the journey: forwards to the real server, logs each request line, and holds back
only the answers to the requests it is told to, so the journey can control when a pairing or an
unregistration finishes.

usage: delay_proxy.py LISTEN_PORT SERVER_PORT PAIR_DELAY_SECONDS DELETE_DELAY_SECONDS REQUEST_LOG

Prints "ready" on stdout once it is listening, so the journey does not have to guess from a port probe
whether this process, rather than another one, owns the port.
"""
import asyncio
import sys
import time

listen_port, server_port = int(sys.argv[1]), int(sys.argv[2])
pair_delay, delete_delay, request_log = float(sys.argv[3]), float(sys.argv[4]), sys.argv[5]


def note(line):
    with open(request_log, "a") as f:
        f.write(f"{time.time():.3f} {line}\n")


class Conn:
    hold_until = 0.0


async def to_server(reader, writer, conn):
    try:
        while data := await reader.read(65536):
            line = data.split(b"\r\n", 1)[0].decode("latin-1")
            if line.startswith(("GET ", "POST ", "DELETE ", "PUT ", "PATCH ")):
                note(line)
                if "/api/v1/devices/pair" in line:
                    conn.hold_until = time.time() + pair_delay
                elif line.startswith("DELETE /api/v1/device/me"):
                    conn.hold_until = time.time() + delete_delay
            writer.write(data)
            await writer.drain()
    except (ConnectionError, asyncio.CancelledError):
        pass
    finally:
        writer.close()


async def to_client(reader, writer, conn):
    try:
        while data := await reader.read(65536):
            wait = conn.hold_until - time.time()
            if wait > 0:
                await asyncio.sleep(wait)
            writer.write(data)
            await writer.drain()
    except (ConnectionError, asyncio.CancelledError):
        pass
    finally:
        writer.close()


async def handle(client_r, client_w):
    try:
        server_r, server_w = await asyncio.open_connection("127.0.0.1", server_port)
    except OSError:
        client_w.close()
        return
    conn = Conn()
    await asyncio.gather(to_server(client_r, server_w, conn), to_client(server_r, client_w, conn))


async def main():
    server = await asyncio.start_server(handle, "127.0.0.1", listen_port)
    print("ready", flush=True)
    async with server:
        await server.serve_forever()


asyncio.run(main())
