// studiotest stands in for the studio side until FastVideo Sender has it: it connects to SRT Bridge with the link of
// the data channel and shows the tally of the four cameras on a page of this PC (http://127.0.0.1:8895).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"

	"fastvideoreceiver/datalink"
)

type studio struct {
	mu       sync.Mutex
	link     *datalink.Link
	valid    bool
	states   []byte
	received int
	changes  int
	last     string
}

func (s *studio) connect(text string) error {
	a, err := datalink.Parse(text)
	if err != nil {
		return err
	}
	s.mu.Lock()
	old := s.link
	s.link, s.states, s.valid = nil, nil, false
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}
	name, _ := os.Hostname()
	l := datalink.Start(a, datalink.Options{Role: "studio", Channel: "ctl", ID: datalink.NewID(), Name: name + " (test)", OnFrame: s.frame})
	s.mu.Lock()
	s.link = l
	s.mu.Unlock()
	return nil
}

func (s *studio) frame(f datalink.Frame) {
	if f.Type != datalink.Tally {
		return
	}
	valid, states, ok := datalink.DecodeTally(f.Payload)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.received++
	if now := fmt.Sprint(valid, states); now != s.last {
		s.last = now
		s.changes++
		log.Printf("tally valid=%v %v", valid, states)
	}
	s.valid, s.states = valid, states
}

func (s *studio) state() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[string]any{"valid": s.valid, "states": append([]int{}, ints(s.states)...), "received": s.received, "changes": s.changes}
	if s.link != nil {
		m["link"] = s.link.Status()
	}
	return m
}

func ints(b []byte) (out []int) {
	for _, v := range b {
		out = append(out, int(v))
	}
	return out
}

func main() {
	addr := flag.String("web", "127.0.0.1:8895", "address of the page")
	link := flag.String("link", "", "link of the data channel (can also be pasted on the page)")
	quiet := flag.Bool("no-browser", false, "do not open the page")
	flag.Parse()
	s := &studio{}
	if *link != "" {
		if err := s.connect(*link); err != nil {
			log.Fatal(err)
		}
	}
	http.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, page)
	})
	http.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(s.state()) })
	http.HandleFunc("POST /link", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Link string }
		if r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if err := s.connect(in.Link); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
	})
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("page on http://%s/ - close this window to end", ln.Addr())
	if !*quiet {
		time.AfterFunc(200*time.Millisecond, func() {
			exec.Command("rundll32", "url.dll,FileProtocolHandler", "http://"+ln.Addr().String()+"/").Start()
		})
	}
	log.Fatal(http.Serve(ln, nil))
}

const page = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Studio test</title>
<style>body{margin:0;padding:20px;background:#0b1220;color:#e6edf7;font:16px system-ui}form{display:flex;gap:8px;margin-bottom:12px}
input{flex:1;font:inherit;padding:8px}button{font:inherit;padding:8px 18px}#line{min-height:24px;margin-bottom:16px}
#cams{display:grid;grid-template-columns:repeat(4,1fr);gap:14px}.c{border:5px solid #3d5a96;border-radius:14px;padding:30px 8px;text-align:center}
.c b{display:block;font-size:min(4.4vw,56px)}.pgm{background:#d8141f;color:#fff;border-color:#fff}.prv{background:#35c46a;color:#04210f;border:5px dashed #06331a}</style>
<h1>Studio test</h1><form id="f"><input id="l" type="password" placeholder="paste the link of the data channel from SRT Bridge"><button>Connect</button></form>
<div id="line">-</div><div id="cams"></div><script>
const cams=document.getElementById('cams'),line=document.getElementById('line');
for(let i=1;i<=4;i++){const d=document.createElement('div');d.className='c';d.append('Camera '+i,document.createElement('b'));cams.append(d)}
document.getElementById('f').onsubmit=async e=>{e.preventDefault();const r=await fetch('/link',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({link:document.getElementById('l').value})});if(!r.ok)alert(await r.text())};
setInterval(async()=>{let s;try{s=await(await fetch('/state')).json()}catch{line.textContent='The test program has ended.';return}
const l=s.link,on=l&&l.connected&&l.peers&&l.peers.length;
line.textContent=!l?'No link yet.':!l.connected?'Not connected: '+(l.error||'connecting'):!on?'Connected to SRT Bridge, no control room.':'Control room: '+l.peers.join(', ')+' | there and back '+l.rtt_ms.toFixed(1)+' ms | '+s.changes+' changes in '+s.received+' messages';
[...cams.children].forEach((d,i)=>{const v=on&&s.valid&&s.states.length>i?s.states[i]:-1;d.className='c '+(v==2?'pgm':v==1?'prv':'');d.lastChild.textContent=v==2?'PROGRAM':v==1?'PREVIEW':v==0?'OFF':'NO TALLY'})},100);
</script></html>`
