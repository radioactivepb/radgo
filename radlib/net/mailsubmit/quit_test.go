package mailsubmit

import "testing"

// A server that accepts the message and then fails QUIT has the message:
// an error would have the caller send it a second time.
func TestSendMailQuitFailsAfterAccept(t *testing.T) {
	for name, quit := range map[string]func(*sconn){
		"refused": func(s *sconn) { s.send("421 4.3.2 shutting down") },
		"garbage": func(s *sconn) { s.send("what") },
		"closed":  func(*sconn) {},
	} {
		t.Run(name, func(t *testing.T) {
			addr := serve(t, func(s *sconn) {
				s.greet()
				s.expect("MAIL FROM:*")
				s.send("250 ok")
				for range 3 {
					s.expect("RCPT TO:*")
					s.send("250 ok")
				}
				s.expect("DATA")
				s.send("354 go")
				s.data()
				s.send("250 queued")
				s.expect("QUIT")
				quit(s)
			})
			if err := SendMail(ctxT(t), addr, &Options{TLS: NoTLS}, testMessage()); err != nil {
				t.Errorf("SendMail: %v", err)
			}
		})
	}
}
