package server

import (
	"fmt"
	"net"
	"strings"

	"homelabdns/internal/config"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
)

type Server struct {
	TTL     uint32
	Records map[string]config.Record
}

func LoadServer(cfg config.Config) (*Server, error) {
	if cfg.TTL == 0 {
		cfg.TTL = 60
	}
	if len(cfg.Records) == 0 {
		return nil, fmt.Errorf("config contains no records")
	}

	srv := &Server{TTL: cfg.TTL, Records: make(map[string]config.Record, len(cfg.Records))}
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
		if _, exists := srv.Records[name]; exists {
			return nil, fmt.Errorf("duplicate record %q", name)
		}
		srv.Records[name] = record
	}
	return srv, nil
}

func normalizeName(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
}

func (s *Server) BuildDNSResponse(data []byte) ([]byte, error) {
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
		if _, found := s.Records[name]; !found {
			response.ResponseCode = layers.DNSResponseCodeNXDomain
			break
		}
		if question.Class != layers.DNSClassIN {
			break
		}
		response.Answers = s.Answers(question, name, 0, make(map[string]bool))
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

func (s *Server) Answers(question layers.DNSQuestion, name string, depth int, visited map[string]bool) []layers.DNSResourceRecord {
	if depth >= 16 || visited[name] {
		return nil
	}
	visited[name] = true

	record, found := s.Records[name]
	if !found {
		return nil
	}

	owner := question.Name
	if depth > 0 {
		owner = []byte(name)
	}
	ttl := s.TTL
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
			answers = append(answers, s.Answers(question, record.CNAME, depth+1, visited)...)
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
