package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"strings"

	"github.com/google/gopacket"
	layers "github.com/google/gopacket/layers"
	"gopkg.in/yaml.v3"
)

func main() {
	address := flag.String("address", "127.0.0.1", "IP address to listen on")
	port := flag.Int("port", 8090, "UDP port to listen on")
	configPath := flag.String("config", "records.yaml", "path to the YAML records file")
	flag.Parse()

	ip := net.ParseIP(*address)
	if ip == nil {
		log.Fatalf("invalid listen address %q", *address)
	}
	if *port < 1 || *port > 65535 {
		log.Fatalf("invalid port %d", *port)
	}

	srv, err := loadServer(*configPath)
	if err != nil {
		log.Fatal(err)
	}

	addr := &net.UDPAddr{IP: ip, Port: *port}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		log.Fatalf("listen on %s: %v", addr, err)
	}
	defer conn.Close()

	log.Printf("serving %d DNS names on UDP %s (TTL %ds)", len(srv.records), addr, srv.ttl)
	buffer := make([]byte, 512)
	for {
		n, clientAddr, err := conn.ReadFromUDP(buffer)
		if err != nil {
			log.Printf("read DNS query: %v", err)
			continue
		}

		response, err := srv.buildDNSResponse(buffer[:n])
		if err != nil {
			log.Printf("decode DNS query from %s: %v", clientAddr, err)
			continue
		}
		if _, err := conn.WriteToUDP(response, clientAddr); err != nil {
			log.Printf("write DNS response to %s: %v", clientAddr, err)
		}
	}
}

type config struct {
	TTL     uint32            `yaml:"ttl"`
	Records map[string]Record `yaml:"records"`
}

type Addresses []net.IP

func (a *Addresses) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		return a.append(node.Value)
	case yaml.SequenceNode:
		for _, item := range node.Content {
			if err := a.append(item.Value); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("must be an IP address or a list of IP addresses")
	}
}

func (a *Addresses) append(value string) error {
	ip := net.ParseIP(value)
	if ip == nil {
		return fmt.Errorf("invalid IP address %q", value)
	}
	*a = append(*a, ip)
	return nil
}

type TextValues []string

func (t *TextValues) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		*t = append(*t, node.Value)
		return nil
	case yaml.SequenceNode:
		for _, item := range node.Content {
			if item.Kind != yaml.ScalarNode {
				return fmt.Errorf("TXT values must be strings")
			}
			*t = append(*t, item.Value)
		}
		return nil
	default:
		return fmt.Errorf("TXT value must be a string or a list of strings")
	}
}

type Record struct {
	Addresses Addresses
	CNAME     string
	TXT       TextValues
	TTL       *uint32
}

func (r *Record) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode || node.Kind == yaml.SequenceNode {
		return node.Decode(&r.Addresses)
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("must be an address, address list, or record object")
	}

	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		var err error
		switch key.Value {
		case "addresses":
			err = value.Decode(&r.Addresses)
		case "cname":
			err = value.Decode(&r.CNAME)
		case "txt":
			err = value.Decode(&r.TXT)
		case "ttl":
			var ttl uint32
			if err = value.Decode(&ttl); err == nil {
				r.TTL = &ttl
			}
		default:
			return fmt.Errorf("unknown field %q", key.Value)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", key.Value, err)
		}
	}
	return nil
}

type server struct {
	ttl     uint32
	records map[string]Record
}

func loadServer(path string) (*server, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}

	var cfg config
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode config %q: %w", path, err)
	}
	if cfg.TTL == 0 {
		cfg.TTL = 60
	}
	if len(cfg.Records) == 0 {
		return nil, fmt.Errorf("config %q contains no records", path)
	}

	srv := &server{ttl: cfg.TTL, records: make(map[string]Record, len(cfg.Records))}
	for name, record := range cfg.Records {
		name = normalizeName(name)
		if name == "" {
			return nil, fmt.Errorf("record name cannot be empty")
		}
		if len(record.Addresses) == 0 && record.CNAME == "" && len(record.TXT) == 0 {
			return nil, fmt.Errorf("record %q is empty", name)
		}
		if record.CNAME != "" {
			record.CNAME = normalizeName(record.CNAME)
			if record.CNAME == "" {
				return nil, fmt.Errorf("record %q has an empty CNAME", name)
			}
			if len(record.Addresses) != 0 || len(record.TXT) != 0 {
				return nil, fmt.Errorf("record %q cannot combine CNAME with other records", name)
			}
		}
		for _, text := range record.TXT {
			if len(text) > 255 {
				return nil, fmt.Errorf("record %q has a TXT value longer than 255 bytes", name)
			}
		}
		if _, exists := srv.records[name]; exists {
			return nil, fmt.Errorf("duplicate record %q", name)
		}
		srv.records[name] = record
	}
	return srv, nil
}

func normalizeName(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
}

func (s *server) buildDNSResponse(data []byte) ([]byte, error) {
	request := &layers.DNS{}
	if err := request.DecodeFromBytes(data, gopacket.NilDecodeFeedback); err != nil {
		return nil, err
	}

	response := layers.DNS{
		ID:        request.ID,
		QR:        true,
		OpCode:    request.OpCode,
		RD:        request.RD,
		AA:        true,
		RA:        false,
		Questions: append([]layers.DNSQuestion(nil), request.Questions...),
	}

	switch {
	case request.QR || request.OpCode != layers.DNSOpCodeQuery || len(request.Questions) == 0:
		response.ResponseCode = layers.DNSResponseCodeFormErr
	case len(request.Questions) != 1:
		response.ResponseCode = layers.DNSResponseCodeNotImp
	default:
		question := request.Questions[0]
		name := normalizeName(string(question.Name))
		if _, found := s.records[name]; !found {
			response.ResponseCode = layers.DNSResponseCodeNXDomain
			break
		}
		if question.Class != layers.DNSClassIN {
			break
		}
		response.Answers = s.answers(question, name, 0, make(map[string]bool))
	}

	buffer := gopacket.NewSerializeBuffer()
	if err := response.SerializeTo(buffer, gopacket.SerializeOptions{
		FixLengths:       true,
		ComputeChecksums: true,
	}); err != nil {
		return nil, fmt.Errorf("serialize DNS response: %w", err)
	}
	return buffer.Bytes(), nil
}

func (s *server) answers(question layers.DNSQuestion, name string, depth int, visited map[string]bool) []layers.DNSResourceRecord {
	if depth >= 16 || visited[name] {
		return nil
	}
	visited[name] = true

	record, found := s.records[name]
	if !found {
		return nil
	}

	owner := question.Name
	if depth > 0 {
		owner = []byte(name)
	}
	ttl := s.ttl
	if record.TTL != nil {
		ttl = *record.TTL
	}
	base := layers.DNSResourceRecord{Name: owner, Class: layers.DNSClassIN, TTL: ttl}
	if record.CNAME != "" {
		answer := base
		answer.Type = layers.DNSTypeCNAME
		answer.CNAME = []byte(record.CNAME)
		answer.DataLength = uint16(len(record.CNAME) + 2)
		answers := []layers.DNSResourceRecord{answer}
		if question.Type != layers.DNSTypeCNAME {
			answers = append(answers, s.answers(question, record.CNAME, depth+1, visited)...)
		}
		return answers
	}

	var answers []layers.DNSResourceRecord
	for _, address := range record.Addresses {
		ipv4 := address.To4()
		switch {
		case question.Type == layers.DNSTypeA && ipv4 != nil:
			answers = append(answers, addressAnswer(base, layers.DNSTypeA, ipv4, 4))
		case question.Type == layers.DNSTypeAAAA && ipv4 == nil:
			answers = append(answers, addressAnswer(base, layers.DNSTypeAAAA, address.To16(), 16))
		}
	}
	if question.Type == layers.DNSTypeTXT && len(record.TXT) != 0 {
		answer := base
		answer.Type = layers.DNSTypeTXT
		for _, text := range record.TXT {
			answer.TXTs = append(answer.TXTs, []byte(text))
		}
		answers = append(answers, answer)
	}
	return answers
}

func addressAnswer(base layers.DNSResourceRecord, recordType layers.DNSType, ip net.IP, length uint16) layers.DNSResourceRecord {
	base.Type = recordType
	base.IP = ip
	base.DataLength = length
	return base
}
