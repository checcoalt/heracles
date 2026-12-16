package nftables

import (
	"encoding/binary"
	"maps"
	"slices"
	"syscall"
	"testing"

	nft "github.com/google/nftables"
	"github.com/mdlayher/netlink"
	"github.com/mdlayher/netlink/nltest"
	"golang.org/x/sys/unix"
)

// fakeKernel answers nftables netlink requests from an in-memory ruleset, so
// Client runs end to end without root. Batches are atomic, as in the kernel.
type fakeKernel struct {
	tables     map[fakeTable]bool
	chains     map[fakeChain]bool
	rules      map[fakeChain][]fakeRule
	nextHandle uint64
	// noBridge refuses tables of the bridge family, like a kernel without
	// CONFIG_NF_TABLES_BRIDGE.
	noBridge bool
	// fail makes every request of the given NFT_MSG_* type fail with the errno.
	fail map[uint16]syscall.Errno
	// batches counts the batches the kernel committed.
	batches int
}

// fakeTable names a table of one family.
type fakeTable struct {
	family byte
	name   string
}

// fakeChain names a chain of one table.
type fakeChain struct {
	table fakeTable
	name  string
}

// fakeRule is a rule as the kernel stores it: its handle and its attributes.
type fakeRule struct {
	handle uint64
	attrs  []netlink.Attribute
}

// newFakeKernel returns an empty ruleset.
func newFakeKernel() *fakeKernel {
	return &fakeKernel{
		tables: map[fakeTable]bool{},
		chains: map[fakeChain]bool{},
		rules:  map[fakeChain][]fakeRule{},
		fail:   map[uint16]syscall.Errno{},
	}
}

// client returns a Client whose connection talks to k.
func (k *fakeKernel) client(t *testing.T, bridgeFilter bool) *Client {
	t.Helper()
	conn, err := nft.New(nft.WithTestDial(k.handle))
	if err != nil {
		t.Fatalf("nft.New: %v", err)
	}
	return &Client{conn: conn, table: testTable, bridgeFilter: bridgeFilter}
}

// testHome is the home id of the clients the tests build; testTable is its
// table.
const testHome = "h1test"

// testTable is the table of testHome's rules.
var testTable = TableName(testHome)

// handle is the nltest.Func: it serves one request or one batch.
func (k *fakeKernel) handle(req []netlink.Message) ([]netlink.Message, error) {
	if len(req) == 0 {
		return nil, nil
	}
	if req[0].Header.Type == netlink.HeaderType(unix.NFNL_MSG_BATCH_BEGIN) {
		return k.batch(req[1 : len(req)-1]), nil
	}
	return k.query(req[0])
}

// msgType returns the NFT_MSG_* type of m.
func msgType(m netlink.Message) uint16 {
	return uint16(m.Header.Type) & 0xff
}

// query answers a GET request.
func (k *fakeKernel) query(m netlink.Message) ([]netlink.Message, error) {
	if errno, ok := k.fail[msgType(m)]; ok {
		return nltest.Error(int(errno), []netlink.Message{m})
	}
	family := m.Data[0]
	attrs := decodeAttrs(m.Data[4:])
	var out []netlink.Message
	switch msgType(m) {
	case unix.NFT_MSG_GETTABLE:
		name := attrString(attrs, unix.NFTA_TABLE_NAME)
		for tb := range k.tables {
			if tb.family == family && (name == "" || tb.name == name) {
				out = append(out, reply(m, unix.NFT_MSG_NEWTABLE, family, []netlink.Attribute{strAttr(unix.NFTA_TABLE_NAME, tb.name)}))
			}
		}
	case unix.NFT_MSG_GETCHAIN:
		name := attrString(attrs, unix.NFTA_CHAIN_NAME)
		for ch := range k.chains {
			if ch.table.family == family && (name == "" || ch.name == name && ch.table.name == attrString(attrs, unix.NFTA_CHAIN_TABLE)) {
				out = append(out, reply(m, unix.NFT_MSG_NEWCHAIN, family, []netlink.Attribute{
					strAttr(unix.NFTA_CHAIN_TABLE, ch.table.name), strAttr(unix.NFTA_CHAIN_NAME, ch.name),
				}))
			}
		}
	case unix.NFT_MSG_GETRULE:
		ch := fakeChain{fakeTable{family, attrString(attrs, unix.NFTA_RULE_TABLE)}, attrString(attrs, unix.NFTA_RULE_CHAIN)}
		if !k.chains[ch] {
			return nltest.Error(int(unix.ENOENT), []netlink.Message{m})
		}
		for _, r := range k.rules[ch] {
			out = append(out, reply(m, unix.NFT_MSG_NEWRULE, family,
				append(slices.Clone(r.attrs), netlink.Attribute{Type: unix.NFTA_RULE_HANDLE, Data: binary.BigEndian.AppendUint64(nil, r.handle)})))
		}
	}
	// A request without the dump flag names one object: it is that, or ENOENT
	if m.Header.Flags&netlink.Dump == 0 && msgType(m) != unix.NFT_MSG_GETRULE {
		if len(out) == 0 {
			return nltest.Error(int(unix.ENOENT), []netlink.Message{m})
		}
		return out[:1], nil
	}
	done := netlink.Message{Header: netlink.Header{Type: netlink.Done, Flags: netlink.Multi, Sequence: m.Header.Sequence, PID: m.Header.PID}}
	for i := range out {
		out[i].Header.Flags |= netlink.Multi
	}
	return append(out, done), nil
}

// batch applies a batch atomically and acknowledges each message, or rejects
// the batch with the errno of its first failing message.
func (k *fakeKernel) batch(msgs []netlink.Message) []netlink.Message {
	next := k.clone()
	acks := make([]netlink.Message, 0, len(msgs))
	failed := false
	for _, m := range msgs {
		errno := next.apply(m)
		if errno != 0 {
			failed = true
		}
		ack, _ := nltest.Error(int(errno), []netlink.Message{m})
		acks = append(acks, ack...)
	}
	if !failed {
		*k = *next
		k.batches++
	}
	return acks
}

// apply performs one batch message on k and returns its errno, 0 on success.
func (k *fakeKernel) apply(m netlink.Message) syscall.Errno {
	if errno, ok := k.fail[msgType(m)]; ok {
		return errno
	}
	family := m.Data[0]
	attrs := decodeAttrs(m.Data[4:])
	switch msgType(m) {
	case unix.NFT_MSG_NEWTABLE:
		if k.noBridge && nft.TableFamily(family) == nft.TableFamilyBridge {
			return unix.EAFNOSUPPORT
		}
		k.tables[fakeTable{family, attrString(attrs, unix.NFTA_TABLE_NAME)}] = true
	case unix.NFT_MSG_DELTABLE:
		tb := fakeTable{family, attrString(attrs, unix.NFTA_TABLE_NAME)}
		if !k.tables[tb] {
			return unix.ENOENT
		}
		delete(k.tables, tb)
		for ch := range k.chains {
			if ch.table == tb {
				delete(k.chains, ch)
				delete(k.rules, ch)
			}
		}
	case unix.NFT_MSG_NEWCHAIN:
		tb := fakeTable{family, attrString(attrs, unix.NFTA_CHAIN_TABLE)}
		if !k.tables[tb] {
			return unix.ENOENT
		}
		k.chains[fakeChain{tb, attrString(attrs, unix.NFTA_CHAIN_NAME)}] = true
	case unix.NFT_MSG_NEWRULE:
		ch := fakeChain{fakeTable{family, attrString(attrs, unix.NFTA_RULE_TABLE)}, attrString(attrs, unix.NFTA_RULE_CHAIN)}
		if !k.chains[ch] {
			return unix.ENOENT
		}
		k.nextHandle++
		k.rules[ch] = append(k.rules[ch], fakeRule{handle: k.nextHandle, attrs: attrs})
	case unix.NFT_MSG_DELRULE:
		ch := fakeChain{fakeTable{family, attrString(attrs, unix.NFTA_RULE_TABLE)}, attrString(attrs, unix.NFTA_RULE_CHAIN)}
		handle := attrUint64(attrs, unix.NFTA_RULE_HANDLE)
		i := slices.IndexFunc(k.rules[ch], func(r fakeRule) bool { return r.handle == handle })
		if i < 0 {
			return unix.ENOENT
		}
		k.rules[ch] = slices.Delete(k.rules[ch], i, i+1)
	}
	return 0
}

// clone returns a deep copy of k's ruleset, for an atomic batch.
func (k *fakeKernel) clone() *fakeKernel {
	c := *k
	c.tables = maps.Clone(k.tables)
	c.chains = maps.Clone(k.chains)
	c.rules = map[fakeChain][]fakeRule{}
	for ch, rs := range k.rules {
		c.rules[ch] = slices.Clone(rs)
	}
	return &c
}

// seed adds testTable, a chain and rules tagged with the given userdata
// directly to the ruleset, as a previous run or another tool would leave them.
func (k *fakeKernel) seed(bc baseChain, udata ...[]byte) {
	k.seedIn(testTable, bc, udata...)
}

// seedIn is seed into the table named table.
func (k *fakeKernel) seedIn(table string, bc baseChain, udata ...[]byte) {
	tb := fakeTable{byte(bc.family), table}
	ch := fakeChain{tb, bc.name}
	k.tables[tb] = true
	k.chains[ch] = true
	for _, u := range udata {
		k.nextHandle++
		k.rules[ch] = append(k.rules[ch], fakeRule{handle: k.nextHandle, attrs: []netlink.Attribute{
			strAttr(unix.NFTA_RULE_TABLE, tb.name), strAttr(unix.NFTA_RULE_CHAIN, ch.name),
			{Type: unix.NFTA_RULE_USERDATA, Data: u},
		}})
	}
}

// tagged returns the userdata of bc's rules, in chain order.
func (k *fakeKernel) tagged(bc baseChain) [][]byte {
	var out [][]byte
	for _, r := range k.rules[fakeChain{fakeTable{byte(bc.family), testTable}, bc.name}] {
		for _, a := range r.attrs {
			if a.Type == unix.NFTA_RULE_USERDATA {
				out = append(out, a.Data)
			}
		}
	}
	return out
}

// reply builds a reply message of NFT_MSG_* type typ to request m.
func reply(m netlink.Message, typ uint16, family byte, attrs []netlink.Attribute) netlink.Message {
	return netlink.Message{
		Header: netlink.Header{
			Type:     netlink.HeaderType(unix.NFNL_SUBSYS_NFTABLES<<8 | typ),
			Sequence: m.Header.Sequence,
			PID:      m.Header.PID,
		},
		Data: append([]byte{family, unix.NFNETLINK_V0, 0, 0}, nltest.MustMarshalAttributes(attrs)...),
	}
}

// decodeAttrs decodes the top-level attributes of a message body.
func decodeAttrs(b []byte) []netlink.Attribute {
	attrs, err := netlink.UnmarshalAttributes(b)
	if err != nil {
		panic(err)
	}
	for i := range attrs {
		attrs[i].Type &^= unix.NLA_F_NESTED
	}
	return attrs
}

// attrString returns the NUL-terminated string attribute typ.
func attrString(attrs []netlink.Attribute, typ uint16) string {
	for _, a := range attrs {
		if a.Type == typ {
			return string(a.Data[:len(a.Data)-1])
		}
	}
	return ""
}

// attrUint64 returns the big-endian uint64 attribute typ.
func attrUint64(attrs []netlink.Attribute, typ uint16) uint64 {
	for _, a := range attrs {
		if a.Type == typ {
			return binary.BigEndian.Uint64(a.Data)
		}
	}
	return 0
}

// strAttr builds a NUL-terminated string attribute.
func strAttr(typ uint16, s string) netlink.Attribute {
	return netlink.Attribute{Type: typ, Data: append([]byte(s), 0)}
}
