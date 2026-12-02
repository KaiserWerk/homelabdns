package main

import (
	"flag"
	"log"
	"net"
	"os"
	"strings"

	"homelabdns/internal/config"
	"homelabdns/internal/server"

	"gopkg.in/yaml.v3"
)

var (
	bindAddress string
	bindPort    int
	configPath  string
)

func main() {
	flag.StringVar(&bindAddress, "address", "127.0.0.1", "IP address to listen on")
	flag.IntVar(&bindPort, "port", 8090, "UDP port to listen on")
	flag.StringVar(&configPath, "config", "records.yaml", "path to the YAML records file")
	flag.Parse()

	ip := net.ParseIP(bindAddress)
	if ip == nil {
		log.Fatalf("invalid listen address %q", bindAddress)
	}
	if bindPort < 1 || bindPort > 65535 {
		log.Fatalf("invalid port %d", bindPort)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		log.Fatalf("read config %q: %v", configPath, err)
	}

	var cfg config.Config
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		log.Fatalf("decode config %q: %v", configPath, err)
	}

	srv, err := server.LoadServer(cfg)
	if err != nil {
		log.Fatal(err)
	}

	addr := &net.UDPAddr{IP: ip, Port: bindPort}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		log.Fatalf("listen on %s: %v", addr, err)
	}
	defer conn.Close()

	log.Printf("serving %d DNS names on UDP %s (TTL %ds)", len(srv.Records), addr, srv.TTL)
	buffer := make([]byte, 512)
	for {
		n, clientAddr, err := conn.ReadFromUDP(buffer)
		if err != nil {
			log.Printf("read DNS query: %v", err)
			continue
		}

		response, err := srv.BuildDNSResponse(buffer[:n])
		if err != nil {
			log.Printf("decode DNS query from %s: %v", clientAddr, err)
			continue
		}
		if _, err := conn.WriteToUDP(response, clientAddr); err != nil {
			log.Printf("write DNS response to %s: %v", clientAddr, err)
		}
	}
}
