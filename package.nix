{
  buildGoModule,
  lib,
}:
buildGoModule rec {
  pname = "carbonctl";
  version = "0.2.0";

  # Go sources and the module files only, so editing this package's README,
  # its NixOS module does not rebuild the binary — and
  # does not move the closure of every host that installs it.
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./go.mod
      ./go.sum
      (lib.fileset.fileFilter (file: file.hasExt "go") ./.)
      ./printer/testdata
      ./sdcp/testdata
      ./api/openapi.json
      ./web/page
    ];
  };
  vendorHash = "sha256-1dk80Phue6VpErlt5fbqq0u6QgJT5nSYKIVBwZhBs3Q=";

  subPackages = [ "cmd/carbonctl" ];

  # Nonempty subPackages narrows the tests to cmd/carbonctl; run them all.
  checkPhase = ''
    runHook preCheck
    go test ./...
    runHook postCheck
  '';

  ldflags = [
    "-s"
    "-w"
    "-X main.version=${version}"
  ];

  meta = {
    description = "Server that owns an Elegoo Centauri Carbon, with an HTTP API, MCP and a command line";
    mainProgram = "carbonctl";
    license = lib.licenses.mit;
    platforms = lib.platforms.linux;
  };
}
