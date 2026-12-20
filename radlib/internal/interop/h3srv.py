"""HTTP/3 test server for net/quic and net/http3 (see README.md).

usage: h3srv.py CERT.pem KEY.pem PORT
"""
import asyncio, sys
from aioquic.asyncio import serve, QuicConnectionProtocol
from aioquic.quic.configuration import QuicConfiguration
from aioquic.h3.connection import H3Connection, H3_ALPN
from aioquic.h3.events import HeadersReceived, DataReceived

class P(QuicConnectionProtocol):
    def __init__(self, *a, **k):
        super().__init__(*a, **k); self.h3=None; self.reqs={}
    def quic_event_received(self, ev):
        if self.h3 is None: self.h3=H3Connection(self._quic)
        for e in self.h3.handle_event(ev):
            if isinstance(e, HeadersReceived):
                h=dict(e.headers); self.reqs[e.stream_id]=[h, bytearray()]
                if e.stream_ended: self.respond(e.stream_id)
            elif isinstance(e, DataReceived):
                self.reqs[e.stream_id][1]+=e.data
                if e.stream_ended: self.respond(e.stream_id)
    def respond(self, sid):
        h, body = self.reqs.pop(sid)
        m=h[b':method'].decode(); p=h[b':path'].decode()
        if p=='/big': out=bytes((i*7)&255 for i in range(5<<20))
        elif p=='/up': out=b'body=%d %s' % (len(body), bytes(body[:8]))
        else: out=('%s %s HTTP/3\n' % (m,p)).encode()
        self.h3.send_headers(sid, [(b':status', b'200'), (b'content-length', str(len(out)).encode()), (b'server', b't')])
        self.h3.send_data(sid, out, end_stream=True)
        self.transmit()

async def main():
    c=QuicConfiguration(is_client=False, alpn_protocols=H3_ALPN, max_datagram_frame_size=65536)
    c.load_cert_chain(sys.argv[1], sys.argv[2])
    await serve('127.0.0.1', int(sys.argv[3]), configuration=c, create_protocol=P)
    await asyncio.Future()
asyncio.run(main())
