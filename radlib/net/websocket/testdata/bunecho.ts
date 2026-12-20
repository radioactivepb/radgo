// WebSocket echo server for TestInterop (uWebSockets inside Bun).
//   bun net/websocket/testdata/bunecho.ts 9301 &
//   WS_TEST_URL=ws://127.0.0.1:9301/ go test ./net/websocket -run Interop
const port = Number(process.argv[2] ?? 9301);
Bun.serve({
  port,
  hostname: "127.0.0.1",
  fetch(req, server) {
    if (server.upgrade(req)) return;
    return new Response("not websocket", { status: 400 });
  },
  websocket: {
    perMessageDeflate: true,
    maxPayloadLength: 64 << 20,
    message(ws, msg) { ws.send(msg); },
  },
});
