// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// namesLeadTo makes this process resolve names at a server of the test, which knows only the given
// ones, until the test ends. It gives the count of questions that server got.
func namesLeadTo(t *testing.T, addresses map[string][4]byte) *atomic.Int64 {
	t.Helper()
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	asked := &atomic.Int64{}
	go func() {
		question := make([]byte, 1500)
		for {
			n, from, err := server.ReadFrom(question)
			if err != nil {
				return // the test ended and closed the server
			}
			asked.Add(1)
			// A question without an answer ends in a time-out, which the test sees as another refusal.
			if answer, err := answerTo(question[:n], addresses); err == nil {
				_, _ = server.WriteTo(answer, from)
			}
		}
	}()
	before := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", server.LocalAddr().String())
	}}
	t.Cleanup(func() {
		net.DefaultResolver = before
		_ = server.Close()
	})
	return asked
}

func answerTo(question []byte, addresses map[string][4]byte) ([]byte, error) {
	var m dnsmessage.Message
	if err := m.Unpack(question); err != nil {
		return nil, err
	}
	if len(m.Questions) != 1 {
		return nil, errors.New("not one question")
	}
	q := m.Questions[0]
	m.Response, m.Additionals = true, nil
	address, known := addresses[q.Name.String()]
	switch {
	case !known:
		m.RCode = dnsmessage.RCodeNameError
	case q.Type == dnsmessage.TypeA:
		m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class}, Body: &dnsmessage.AResource{A: address}}}
	}
	return m.Pack()
}

// visitorsOf counts the connections made to an address of this machine and gives the address it
// listens on.
func visitorsOf(t *testing.T, address string) (string, *atomic.Int64) {
	t.Helper()
	visitors := &atomic.Int64{}
	l, err := net.Listen("tcp", address)
	if err != nil {
		// Only port 443 can be taken or forbidden; the refusal each call must give is checked all the same.
		t.Logf("not listening on %s: %v", address, err)
		return address, visitors
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return // the test ended and closed the listener
			}
			visitors.Add(1)
			_ = c.Close()
		}
	}()
	return l.Addr().String(), visitors
}

// The calls the gateway makes, with the client they really use: a name that leads into the network of
// this installation is refused after it was resolved, also where private addresses are open for other
// calls and a proxy is set, and nothing is reached (spec 127, D67).
func TestAPreviewOfANameThatLeadsInsideReachesNothing(t *testing.T) {
	inside := [][4]byte{{127, 0, 0, 1}, {10, 0, 0, 1}, {169, 254, 169, 254}, {192, 168, 1, 1}, {100, 64, 0, 1}, {0, 0, 0, 0}}
	names := map[string][4]byte{}
	for i, address := range inside {
		names[fmt.Sprintf("n%d.example.org.", i)] = address
	}
	asked := namesLeadTo(t, names)
	proxy, throughProxy := visitorsOf(t, "127.0.0.1:0")
	_, here := visitorsOf(t, "127.0.0.1:443")
	t.Setenv("HTTPS_PROXY", "http://"+proxy)
	t.Setenv("NO_PROXY", "")
	s := connectionService(t, true)
	s.options.RefuseLoopback = false
	for i, address := range inside {
		a := previewOf(t, s, fmt.Sprintf("https://n%d.example.org/", i))
		before := asked.Load()
		if _, _, err := s.PreviewPage(t.Context(), a); !errors.Is(err, PreviewNotPublic) {
			t.Errorf("a page at %v: %v", address, err)
		}
		if _, err := s.PreviewPicture(t.Context(), a); !errors.Is(err, PreviewNotPublic) {
			t.Errorf("a picture at %v: %v", address, err)
		}
		if asked.Load() == before {
			t.Errorf("the name for %v was not resolved", address)
		}
	}
	if throughProxy.Load() != 0 || here.Load() != 0 {
		t.Errorf("%d connections reached the proxy and %d this machine", throughProxy.Load(), here.Load())
	}
}
