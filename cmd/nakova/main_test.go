package main

import "testing"

func TestRepositoryOption(t *testing.T) {
	values := make(map[string]string)
	parse := repositoryOption("description", values)
	for _, bad := range []string{"missing", "=text", "name="} {
		if parse(bad) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if err := parse("source=A small = repository"); err != nil || values["source"] != "A small = repository" {
		t.Fatalf("description: %v %v", values, err)
	}
	if parse("source=duplicate") == nil {
		t.Fatal("accepted duplicate description")
	}
}

func TestRepoSpec(t *testing.T) {
	for _, tc := range []struct{ input, name, path string }{
		{"../cgit", "cgit", "../cgit"}, {"/srv/git/project.git/", "project", "/srv/git/project.git/"},
		{".", "nakova", "."},
		{"public=/srv/git/private-name.git", "public", "/srv/git/private-name.git"},
	} {
		name, path, err := repoSpec(tc.input)
		if err != nil || name != tc.name || path != tc.path {
			t.Fatalf("%q: %q %q %v", tc.input, name, path, err)
		}
	}
	for _, input := range []string{"", "name=", "=/path"} {
		if _, _, err := repoSpec(input); err == nil {
			t.Fatalf("invalid spec %q accepted", input)
		}
	}
}
