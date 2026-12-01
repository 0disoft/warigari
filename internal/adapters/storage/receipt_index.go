package storage

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"regexp"
	"warigari/internal/domain"
)

const receiptLeafSize = 32

var receiptDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

type receiptIndexNode struct {
	Entries  map[string]domain.Receipt `json:"entries,omitempty"`
	Children map[string]string         `json:"children,omitempty"`
}

func receiptNodeName(digest string) string {
	return "receipt-index/" + digest[len("sha256:"):] + ".json"
}

func (s *Store) readReceiptNode(root *os.Root, digest string) (receiptIndexNode, error) {
	var node receiptIndexNode
	if root == nil || !receiptDigest.MatchString(digest) {
		return node, domain.Fail("SCHEMA_INVALID", "The receipt index reference is invalid.")
	}
	info, err := root.Lstat("receipt-index")
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return node, domain.Fail("IO_FAILED", "The receipt index directory is missing or linked.")
	}
	raw, err := read(root, receiptNodeName(digest))
	if err != nil || domain.Digest(raw) != digest {
		return node, domain.Fail("IO_FAILED", "A receipt index node is unavailable or changed.")
	}
	if err := s.checkDocument("receipt-index-node", raw); err != nil {
		return node, err
	}
	if err := json.Unmarshal(raw, &node); err != nil {
		return node, err
	}
	for key, record := range node.Entries {
		if key != record.RequestID && key != record.PlanID {
			return node, domain.Fail("SCHEMA_INVALID", "A receipt index entry does not match its key.")
		}
	}
	return node, nil
}

func (s *Store) checkReceiptIndex(root *os.Root, snapshot domain.Snapshot) error {
	if snapshot.ReceiptIndex == "" {
		return nil
	}
	_, err := s.readReceiptNode(root, snapshot.ReceiptIndex)
	return err
}

func receiptSlot(key string, depth int) string {
	sum := sha256.Sum256([]byte(key))
	digit := sum[depth/2]
	if depth%2 == 0 {
		digit >>= 4
	}
	const hex = "0123456789abcdef"
	return hex[digit&15 : (digit&15)+1]
}

func (s *Store) findReceipt(root *os.Root, snapshot domain.Snapshot, key string) (*domain.Receipt, error) {
	if snapshot.ReceiptIndex == "" {
		for _, record := range snapshot.Receipts {
			if key == record.RequestID || key == record.PlanID {
				return &record, nil
			}
		}
		return nil, nil
	}
	digest := snapshot.ReceiptIndex
	for depth := 0; digest != ""; depth++ {
		node, err := s.readReceiptNode(root, digest)
		if err != nil {
			return nil, err
		}
		if node.Entries != nil {
			if record, ok := node.Entries[key]; ok {
				return &record, nil
			}
			return nil, nil
		}
		if depth >= sha256.Size*2 {
			return nil, domain.Fail("SCHEMA_INVALID", "The receipt index exceeds its supported depth.")
		}
		digest = node.Children[receiptSlot(key, depth)]
	}
	return nil, nil
}

func rememberReceipt(entries map[string]domain.Receipt, record domain.Receipt) {
	entries[record.RequestID] = record
	if _, ok := entries[record.PlanID]; !ok {
		entries[record.PlanID] = record
	}
}

// updateReceiptIndex replaces only the branches touched by this commit. Old
// nodes remain available to the snapshots and journals that still name them.
func (s *Store) updateReceiptIndex(root *os.Root, digest string, entries map[string]domain.Receipt, depth int) (string, error) {
	var node receiptIndexNode
	if digest != "" {
		var err error
		node, err = s.readReceiptNode(root, digest)
		if err != nil {
			return "", err
		}
	}
	if len(node.Children) == 0 {
		merged := make(map[string]domain.Receipt, len(node.Entries)+len(entries))
		maps.Copy(merged, node.Entries)
		maps.Copy(merged, entries)
		if len(merged) <= receiptLeafSize {
			return s.writeReceiptNode(root, receiptIndexNode{Entries: merged})
		}
		entries = merged
	}
	if depth >= sha256.Size*2 {
		return "", domain.Fail("SCHEMA_INVALID", "The receipt index exceeds its supported depth.")
	}
	if node.Children == nil {
		node.Children = make(map[string]string)
	}
	groups := make(map[string]map[string]domain.Receipt)
	for key, entry := range entries {
		slot := receiptSlot(key, depth)
		group := groups[slot]
		if group == nil {
			group = make(map[string]domain.Receipt)
			groups[slot] = group
		}
		group[key] = entry
	}
	for slot, group := range groups {
		child, err := s.updateReceiptIndex(root, node.Children[slot], group, depth+1)
		if err != nil {
			return "", err
		}
		node.Children[slot] = child
	}
	return s.writeReceiptNode(root, receiptIndexNode{Children: node.Children})
}

func (s *Store) writeReceiptNode(root *os.Root, node receiptIndexNode) (string, error) {
	raw, err := domain.Encode(node)
	if err != nil {
		return "", err
	}
	digest := domain.Digest(raw)
	name := receiptNodeName(digest)
	existing, err := read(root, name)
	if err == nil {
		if domain.Digest(existing) != digest {
			return "", domain.Fail("IO_FAILED", "An immutable receipt index node was changed.")
		}
		return digest, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := s.checkDocument("receipt-index-node", raw); err != nil {
		return "", err
	}
	return digest, atomic(root, name, raw)
}

func (s *Store) saveReceiptEntries(root *os.Root, snapshot *domain.Snapshot, entries map[string]domain.Receipt) error {
	if len(entries) == 0 {
		return nil
	}
	_, statErr := root.Lstat("receipt-index")
	if err := directory(root, "receipt-index"); err != nil {
		return err
	}
	if errors.Is(statErr, os.ErrNotExist) {
		if err := syncDirectory(root, "."); err != nil {
			return err
		}
	}
	digest, err := s.updateReceiptIndex(root, snapshot.ReceiptIndex, entries, 0)
	if err != nil {
		return err
	}
	snapshot.ReceiptIndex = digest
	snapshot.Receipts = []domain.Receipt{}
	return nil
}

func inlineReceiptEntries(snapshot domain.Snapshot) map[string]domain.Receipt {
	entries := make(map[string]domain.Receipt, len(snapshot.Receipts)*2+2)
	for _, record := range snapshot.Receipts {
		rememberReceipt(entries, record)
	}
	return entries
}

func (s *Store) compactReceiptHistory(root *os.Root, snapshot *domain.Snapshot) error {
	if len(snapshot.Receipts) == 0 {
		return nil
	}
	return s.saveReceiptEntries(root, snapshot, inlineReceiptEntries(*snapshot))
}

func (s *Store) addReceipt(root *os.Root, snapshot *domain.Snapshot, record domain.Receipt) error {
	previous, err := s.findReceipt(root, *snapshot, record.RequestID)
	if err != nil {
		return err
	}
	if previous != nil {
		return domain.Fail("REQUEST_ID_REUSED", "This request already has a durable receipt.")
	}
	entries := inlineReceiptEntries(*snapshot)
	entries[record.RequestID] = record
	first, err := s.findReceipt(root, *snapshot, record.PlanID)
	if err != nil {
		return err
	}
	if first == nil {
		entries[record.PlanID] = record
	}
	return s.saveReceiptEntries(root, snapshot, entries)
}

func (s *Store) visitReceiptEntries(root *os.Root, snapshot domain.Snapshot, seen map[string]bool, visit func(string, domain.Receipt)) error {
	if snapshot.ReceiptIndex == "" {
		firstByPlan := make(map[string]bool)
		for _, record := range snapshot.Receipts {
			visit(record.RequestID, record)
			if !firstByPlan[record.PlanID] {
				visit(record.PlanID, record)
				firstByPlan[record.PlanID] = true
			}
		}
		return nil
	}
	var walk func(string, int) error
	walk = func(digest string, depth int) error {
		if seen[digest] {
			return nil
		}
		if depth > sha256.Size*2 {
			return domain.Fail("SCHEMA_INVALID", "The receipt index exceeds its supported depth.")
		}
		node, err := s.readReceiptNode(root, digest)
		if err != nil {
			return err
		}
		for key, record := range node.Entries {
			visit(key, record)
		}
		for _, child := range node.Children {
			if err := walk(child, depth+1); err != nil {
				return err
			}
		}
		seen[digest] = true
		return nil
	}
	return walk(snapshot.ReceiptIndex, 0)
}

func snapshotForPlan(snapshot domain.Snapshot) domain.Snapshot {
	snapshot.Receipts = []domain.Receipt{}
	snapshot.ReceiptIndex = ""
	return domain.Clone(snapshot)
}
