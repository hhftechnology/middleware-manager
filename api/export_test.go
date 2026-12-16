package api

// RouteTable is the whole route table as TestRouteTable checks it, for the
// integration test in package api_test, which drives every route of it.
func RouteTable() [][2]string {
	table := make([][2]string, 0, len(wantRoutes))
	for _, r := range wantRoutes {
		table = append(table, [2]string{r.method, r.path})
	}
	return table
}
