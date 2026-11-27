{ lib, buildGoModule, rev }:
buildGoModule {
  pname = "homelab-syslog";
  version = "0-${rev}";
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./go.mod
      ./cmd
      ./internal
    ];
  };
  # Standard library only: nothing to vendor.
  vendorHash = null;
  env.CGO_ENABLED = "0";
  ldflags = [
    "-s"
    "-w"
    "-X main.version=${rev}"
  ];
  meta.mainProgram = "homelab-syslog";
}
