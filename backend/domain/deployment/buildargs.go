package deployment

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"heracles/backend/adapters/docker"
)

// DockerfileArg is one ARG a Dockerfile declares, with the default it sets,
// if any.
type DockerfileArg struct {
	Name       string
	Default    string
	HasDefault bool
}

// ParseDockerfileArgs returns the ARGs the Dockerfile read from r declares,
// in declaration order, each once; the first default given to a name wins.
// Line continuations are joined and comments skipped.
func ParseDockerfileArgs(r io.Reader) ([]DockerfileArg, error) {
	var args []DockerfileArg
	index := map[string]int{}
	scanner := bufio.NewScanner(r)
	var logical strings.Builder
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// A trailing backslash continues the instruction on the next line
		if cont, ok := strings.CutSuffix(line, `\`); ok {
			logical.WriteString(cont + " ")
			continue
		}
		logical.WriteString(line)
		instruction := logical.String()
		logical.Reset()
		if strings.HasPrefix(instruction, "#") {
			continue
		}
		fields := shellFields(instruction)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "ARG") {
			continue
		}
		for _, field := range fields[1:] {
			name, value, hasDefault := strings.Cut(field, "=")
			arg := DockerfileArg{Name: name, Default: unquote(value), HasDefault: hasDefault}
			i, seen := index[name]
			switch {
			case !seen:
				index[name] = len(args)
				args = append(args, arg)
			case hasDefault && !args[i].HasDefault:
				args[i] = arg
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read Dockerfile: %w", err)
	}
	return args, nil
}

// shellFields splits s at whitespace outside double or single quotes,
// keeping the quotes in the fields.
func shellFields(s string) []string {
	var fields []string
	var field strings.Builder
	var quote rune
	inField := false
	for _, r := range s {
		switch {
		case quote != 0:
			field.WriteRune(r)
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote, inField = r, true
			field.WriteRune(r)
		case r == ' ' || r == '\t':
			if inField {
				fields = append(fields, field.String())
				field.Reset()
				inField = false
			}
		default:
			inField = true
			field.WriteRune(r)
		}
	}
	if inField {
		fields = append(fields, field.String())
	}
	return fields
}

// unquote strips one pair of matching double or single quotes from s.
func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// BuildArg is one build argument of a framework image: its Dockerfile
// default, the configured override, and the value the image is built with.
type BuildArg struct {
	Name string
	// Value is the override when set, else the default.
	Value      string
	Default    string
	HasDefault bool
	Overridden bool
	// Declared is false for an override the Dockerfile declares no ARG for.
	Declared bool
}

// dockerfilePath is the Dockerfile img is built from.
func (img FrameworkImage) dockerfilePath() string {
	return filepath.Join(img.ContextDir, cmp.Or(img.Dockerfile, "Dockerfile"))
}

// ResolveBuildArgs reads img's Dockerfile and returns every ARG it declares,
// in declaration order, then every override it does not declare, by name.
// An image without a build context has none.
func (img FrameworkImage) ResolveBuildArgs() ([]BuildArg, error) {
	if img.ContextDir == "" {
		return nil, nil
	}
	f, err := os.Open(img.dockerfilePath())
	if err != nil {
		return nil, fmt.Errorf("build arguments of %s: %w", img.Ref, err)
	}
	defer func() { _ = f.Close() }()
	declared, err := ParseDockerfileArgs(f)
	if err != nil {
		return nil, fmt.Errorf("build arguments of %s: %w", img.Ref, err)
	}
	return resolveBuildArgs(declared, img.BuildArgs), nil
}

// resolveBuildArgs merges the Dockerfile's declared ARGs with overrides.
func resolveBuildArgs(declared []DockerfileArg, overrides map[string]string) []BuildArg {
	out := make([]BuildArg, 0, len(declared)+len(overrides))
	known := map[string]bool{}
	for _, d := range declared {
		known[d.Name] = true
		arg := BuildArg{Name: d.Name, Value: d.Default, Default: d.Default, HasDefault: d.HasDefault, Declared: true}
		if v, ok := overrides[d.Name]; ok {
			arg.Value, arg.Overridden = v, true
		}
		out = append(out, arg)
	}
	var extra []string
	for name := range overrides {
		if !known[name] {
			extra = append(extra, name)
		}
	}
	slices.Sort(extra)
	for _, name := range extra {
		out = append(out, BuildArg{Name: name, Value: overrides[name], Overridden: true})
	}
	return out
}

// CheckBuildArgs reports an override img's Dockerfile declares no ARG for,
// naming the ARGs it does declare. An image without overrides is not read.
func (img FrameworkImage) CheckBuildArgs() error {
	if len(img.BuildArgs) == 0 {
		return nil
	}
	args, err := img.ResolveBuildArgs()
	if err != nil {
		return err
	}
	var declared, unknown []string
	for _, a := range args {
		if a.Declared {
			declared = append(declared, a.Name)
		} else {
			unknown = append(unknown, a.Name)
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("build arguments %s of %s are not ARGs of %s, which declares %s",
			strings.Join(unknown, ", "), img.Ref, img.dockerfilePath(), strings.Join(declared, ", "))
	}
	return nil
}

// buildSpec is the spec that builds img from its context, after checking
// every override names an ARG of its Dockerfile.
func (img FrameworkImage) buildSpec() (docker.BuildSpec, error) {
	if err := img.CheckBuildArgs(); err != nil {
		return docker.BuildSpec{}, err
	}
	return docker.BuildSpec{Tag: img.Ref, ContextDir: img.ContextDir, DockerfilePath: img.Dockerfile, Args: img.BuildArgs}, nil
}
