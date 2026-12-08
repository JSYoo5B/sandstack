package identity

type Consumer struct {
	ID          string
	Secret      string
	Description *string
	Extra       Attributes
}

func (c Consumer) Clone() Consumer {
	c.Description = cloneString(c.Description)
	c.Extra = c.Extra.Clone()
	return c
}

func (c Consumer) WithoutSecret() Consumer {
	c = c.Clone()
	c.Secret = ""
	return c
}
