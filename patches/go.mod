// This tree holds Xray-core source fragments applied with an overlay.
// It is a separate module so the root module's ./... patterns never try
// to build them as RouteLatch packages.
module routelatch/patches

go 1.27.4
