// Package mesh is the wire between the coordinator and its members: member
// keys and their pairing code, signed requests, badges sealed to a member's key
// (HPKE), the JSON shapes, and the member's HTTP client. It holds no state and
// trusts no transport -- a tunnel, a tailnet or a LAN carries the same bytes.
package mesh
