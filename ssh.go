package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"time"
)

type Key struct{ Name, Fingerprint string }

func (p *Page) loadKeys() {
	u, _ := url.Parse(origin)
	port := os.Getenv("SSH_PORT")
	if port == "" {
		port = "2223"
	}
	p.SSH = "ssh://git@" + net.JoinHostPort(setting("SSH_HOST", u.Hostname()), port) + "/"
	if p.Tab != "keys" {
		return
	}
	rows, e := db.Query("SELECT label,fingerprint FROM ssh_keys WHERE owner=?", p.User)
	if e != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var k Key
		if rows.Scan(&k.Name, &k.Fingerprint) == nil {
			p.Keys = append(p.Keys, k)
		}
	}
}
func keyAction(r *http.Request, user string) string {
	f := r.PostFormValue
	if f("action") == "deleteKey" {
		if _, err := db.Exec("DELETE FROM ssh_keys WHERE owner=? AND fingerprint=?", user, f("fingerprint")); err != nil {
			return "No se pudo eliminar la clave."
		}
	} else {
		pk, _, opts, rest, e := ssh.ParseAuthorizedKey([]byte(f("key")))
		if e != nil || len(opts) != 0 || len(rest) != 0 || len(f("label")) > 80 || f("label") == "" {
			return "Pegá una única clave pública OpenSSH con un nombre."
		}
		if _, e = db.Exec("INSERT INTO ssh_keys VALUES(?,?,?)", ssh.FingerprintSHA256(pk), user, f("label")); e != nil {
			return "Esta clave ya está registrada o no se pudo guardar."
		}
	}
	return ""
}
func startSSH() {
	const file = "/repos/.sdv_host_key"
	if _, e := os.Stat(file); os.IsNotExist(e) {
		_, key, e := ed25519.GenerateKey(rand.Reader)
		check(e)
		block, e := ssh.MarshalPrivateKey(key, "sdv")
		check(e)
		check(os.WriteFile(file, pem.EncodeToMemory(block), 0600))
	}
	b, e := os.ReadFile(file)
	check(e)
	signer, e := ssh.ParsePrivateKey(b)
	check(e)
	config := &ssh.ServerConfig{PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		var name string
		if c.User() != "git" || db.QueryRow("SELECT owner FROM ssh_keys WHERE fingerprint=?", ssh.FingerprintSHA256(key)).Scan(&name) != nil {
			return nil, ssh.ErrNoAuth
		}
		return &ssh.Permissions{Extensions: map[string]string{"owner": name}}, nil
	}}
	config.AddHostKey(signer)
	listener, e := net.Listen("tcp", ":2223")
	check(e)
	go func() {
		for {
			c, e := listener.Accept()
			if e != nil {
				return
			}
			go serveSSH(c, config)
		}
	}()
}

var cloneCommand = regexp.MustCompile("^git-upload-pack '/?([a-z0-9/-]+)\\.git'$")

func serveSSH(c net.Conn, config *ssh.ServerConfig) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(15 * time.Second))
	conn, channels, reqs, e := ssh.NewServerConn(c, config)
	if e != nil {
		return
	}
	defer conn.Close()
	c.SetDeadline(time.Now().Add(15 * time.Minute))
	go ssh.DiscardRequests(reqs)
	for incoming := range channels {
		if incoming.ChannelType() != "session" {
			incoming.Reject(ssh.UnknownChannelType, "Git only")
			continue
		}
		ch, requests, e := incoming.Accept()
		if e != nil {
			return
		}
		defer ch.Close()
		for request := range requests {
			if request.Type != "exec" {
				request.Reply(false, nil)
				continue
			}
			var args struct{ Command string }
			if ssh.Unmarshal(request.Payload, &args) != nil {
				return
			}
			m := cloneCommand.FindStringSubmatch(args.Command)
			var path string
			if m == nil || db.QueryRow("SELECT path FROM nodes WHERE storage=?", m[1]).Scan(&path) != nil || role(conn.Permissions.Extensions["owner"], path) < 1 {
				request.Reply(false, nil)
				return
			}
			request.Reply(true, nil)
			cmd := exec.Command("git", "upload-pack", "--strict", repo(m[1]))
			input, err := cmd.StdinPipe()
			if err != nil {
				return
			}
			go func() { io.Copy(input, ch); input.Close() }()
			cmd.Stdout = ch
			cmd.Stderr = ch.Stderr()
			status := uint32(0)
			if cmd.Run() != nil {
				status = 1
			}
			ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{status}))
			return
		}
	}
}
