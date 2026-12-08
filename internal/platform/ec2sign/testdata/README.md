# EC2 signing source vectors

`source_vectors.json` was generated independently of this Go implementation by
executing `Ec2Signer` from python-keystoneclient **6.0.0**, together with the
Keystone EC2 signature-check and string-comparison functions from
**f6ee80e153b7309b04bca598846431fe9c4a7249**. The public AWS example key and all
request data are fixtures, not deployment credentials.

- [Ec2Signer](https://github.com/openstack/python-keystoneclient/blob/6.0.0/keystoneclient/contrib/ec2/utils.py)
- [EC2 signature verification](https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/ec2tokens.py#L37-L62)
- [Native string comparison](https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/utils.py)

The vectors cover versions 0, 1, 2 and 4; parameter ordering and quoting; Python
value conversion; host retry; header/query v4 forms; POST canonicalization;
legacy Boto handling; and source exception categories. Diagnostic strings in
negative cases describe internal source exceptions. They are not the default
Keystone wire messages: native Unauthorized details are masked when
`insecure_debug` is false.
