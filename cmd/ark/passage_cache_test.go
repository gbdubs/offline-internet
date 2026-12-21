package main

import "testing"

func TestCacheArchivePriority(t *testing.T) {
	for _, a := range []cacheArchive{
		{category: "medical"}, {category: "survival"}, {name: "ready.gov_en_all_2026-10.zim"},
	} {
		if a.priority() != 0 {
			t.Fatalf("not prioritized: %+v", a)
		}
	}
	wiki := cacheArchive{name: "wikipedia_en_top_maxi_2026-12.zim"}
	for _, name := range []string{"wiktionary_en-simple_all.zim", "ark_en_moby-thesaurus.zim", "ark_en_word-books.zim"} {
		if (cacheArchive{name: name}).priority() >= wiki.priority() {
			t.Fatalf("%s should precede Wikipedia", name)
		}
	}
	if wiki.priority() >= (cacheArchive{category: "practical"}).priority() {
		t.Fatal("Wikipedia should precede general reference work")
	}
}
