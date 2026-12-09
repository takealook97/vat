package dockerx

// NewWithBinary returns the shelling client pointed at another executable.
func NewWithBinary(bin string) Client { return &cli{bin: bin} }
