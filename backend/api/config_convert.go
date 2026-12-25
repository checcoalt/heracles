package api

import (
	"heracles/backend/config"
	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// toProtoConfigView maps the saved and the running configuration.
func toProtoConfigView(view orchestration.ConfigView) *heraclesv1.ConfigView {
	return &heraclesv1.ConfigView{Saved: toProtoConfig(view.Saved), Running: toProtoConfig(view.Running), BuildArgs: toProtoBuildArgs(view.BuildArgs)}
}

// toProtoConfig maps every key of cfg under its dotted path.
func toProtoConfig(cfg *config.AppConfig) *heraclesv1.AppConfig {
	values, lists := config.Flatten(cfg)
	out := &heraclesv1.AppConfig{Values: values, Lists: make(map[string]*heraclesv1.ConfigList, len(lists))}
	for path, items := range lists {
		out.Lists[path] = &heraclesv1.ConfigList{Items: items}
	}
	return out
}

// toProtoBuildArgs maps the arguments each image's Dockerfile declares; an
// unreadable one becomes the image's error text.
func toProtoBuildArgs(images []orchestration.FrameworkBuildArgs) []*heraclesv1.FrameworkImageBuildArgs {
	out := make([]*heraclesv1.FrameworkImageBuildArgs, 0, len(images))
	for _, img := range images {
		msg := &heraclesv1.FrameworkImageBuildArgs{Image: img.Image}
		if img.Err != nil {
			msg.Error = img.Err.Error()
		}
		for _, a := range img.Args {
			arg := &heraclesv1.BuildArg{Name: a.Name}
			if a.HasDefault {
				arg.DefaultValue = &a.Default
			}
			msg.Args = append(msg.Args, arg)
		}
		out = append(out, msg)
	}
	return out
}
