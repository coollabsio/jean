// Package pushrelay is the APNs push relay that coollabs hosts at https://api.jean.build/push
// (binary cmd/jean-push-relay).
//
// The App Store build of the Jean iOS app accepts only pushes signed with the coollabs APNs key,
// but Jean servers are self-hosted and do not have that key. Phones register their APNs token here
// and get back a sealed device blob (AES-256-GCM, opaque to the Jean server). Jean servers send
// the blob with a title and body; the relay opens it and sends the push to APNs.
//
// The relay stores nothing. It never logs device tokens, titles or bodies.
// It is standalone: it imports no other Jean package.
package pushrelay
