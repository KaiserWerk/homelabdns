package config

import (
	"fmt"
	"net"

	"gopkg.in/yaml.v3"
)

type Config struct {
	TTL     uint32            `yaml:"ttl"`
	Records map[string]Record `yaml:"records"`
}

type Record struct {
	Addresses Addresses
	CNAME     string
	TXT       TextValues
	TTL       *uint32
}

type TextValues []string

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
