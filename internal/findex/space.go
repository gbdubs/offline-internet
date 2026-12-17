package findex

// DriveMargin is the free space the search builder leaves for the rest of Ark.
const DriveMargin = 512 << 20

// EstimateBytes estimates room for one archive's own index. When a catalog
// supplies the number of articles, allow for titles, links and postings even
// when the source compresses unusually well. Street data uses a separate ratio.
func EstimateBytes(size, articles int64, streets bool) int64 {
	if streets {
		return size/64 + 8<<20
	}
	return max(size/100, articles*256) + 8<<20
}
