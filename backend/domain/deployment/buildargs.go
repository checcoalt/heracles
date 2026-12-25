package deployment

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"maps"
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
// Comment lines are skipped, also between the lines of one instruction, and
// line continuations joined; a default holds no quote and no space.
func ParseDockerfileArgs(r io.Reader) ([]DockerfileArg, error) {
	var args []DockerfileArg
	index := map[string]int{}
	scanner := bufio.NewScanner(r)
	var logical strings.Builder
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "#") {
			continue
		}
		// A trailing backslash continues the instruction on the next line
		if cont, ok := strings.CutSuffix(line, `\`); ok {
			logical.WriteString(cont + " ")
			continue
		}
		logical.WriteString(line)
		instruction := logical.String()
		logical.Reset()
		fields := strings.Fields(instruction)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "ARG") {
			continue
		}
		for _, field := range fields[1:] {
			name, value, hasDefault := strings.Cut(field, "=")
			arg := DockerfileArg{Name: name, Default: value, HasDefault: hasDefault}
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

// dockerfilePath is the Dockerfile img is built from.
func (img FrameworkImage) dockerfilePath() string {
	return filepath.Join(img.ContextDir, cmp.Or(img.Dockerfile, "Dockerfile"))
}

// DeclaredArgs reads img's Dockerfile and returns the ARGs it declares, in
// declaration order.
func (img FrameworkImage) DeclaredArgs() ([]DockerfileArg, error) {
	f, err := os.Open(img.dockerfilePath())
	if err != nil {
		return nil, fmt.Errorf("build arguments of %s: %w", img.Ref, err)
	}
	defer func() { _ = f.Close() }()
	args, err := ParseDockerfileArgs(f)
	if err != nil {
		return nil, fmt.Errorf("build arguments of %s: %w", img.Ref, err)
	}
	return args, nil
}

// checkBuildArgs reports the overrides img's Dockerfile declares no ARG for,
// naming the ARGs it does declare. An image without overrides is not read.
func (img FrameworkImage) checkBuildArgs() error {
	if len(img.BuildArgs) == 0 {
		return nil
	}
	args, err := img.DeclaredArgs()
	if err != nil {
		return err
	}
	unknown := maps.Clone(img.BuildArgs)
	declared := make([]string, len(args))
	for i, a := range args {
		declared[i] = a.Name
		delete(unknown, a.Name)
	}
	if len(unknown) > 0 {
		return fmt.Errorf("build arguments %s of %s are not ARGs of %s, which declares %s",
			strings.Join(slices.Sorted(maps.Keys(unknown)), ", "), img.Ref, img.dockerfilePath(), strings.Join(declared, ", "))
	}
	return nil
}

// buildSpec is the spec that builds img from its context, after checking
// every override names an ARG of its Dockerfile.
func (img FrameworkImage) buildSpec() (docker.BuildSpec, error) {
	if err := img.checkBuildArgs(); err != nil {
		return docker.BuildSpec{}, err
	}
	return docker.BuildSpec{Tag: img.Ref, ContextDir: img.ContextDir, DockerfilePath: img.Dockerfile, Args: img.BuildArgs}, nil
}
