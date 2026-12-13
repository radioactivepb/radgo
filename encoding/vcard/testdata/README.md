# Test data

- `rfc6350.vcf`: the example card from RFC 6350 section 8 (IETF Trust,
  BSD licence as code component), with CRLF line endings.
- `apple30.vcf` and `pbap21.vcf`: written for these tests (radlib-go
  licence) in the shape of an iPhone Contacts export (vCard 3.0, grouped
  X-ABLabel, folded base64 photo) and an iPhone PBAP phonebook and call
  history pull (vCard 2.1, quoted-printable with soft line breaks, bare
  types, X-IRMC-CALL-DATETIME), as seen by RadLink. The photo is a 1x1
  PNG.
