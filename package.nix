{
  buildGoModule,
  lib,
}:
buildGoModule {
  pname = "carbonctl";
  version = "0.1.0";

  # Go sources and the module files only, so editing this package's README,
  # its NixOS module or its module tests does not rebuild the binary — and
  # does not move the closure of every host that installs it.
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./go.mod
      ./go.sum
      (lib.fileset.fileFilter (file: file.hasExt "go") ./.)
      ./sdcp/testdata
    ];
  };
  vendorHash = "sha256-etTEEitb5UXpfXU7o7Kut5sOTiDBKyeeouarUsfIjiw=";

  subPackages = [ "cmd/carbonctl" ];

  # Nonempty subPackages narrows getGoDirs test to cmd/carbonctl only.
  # Internal packages still need to run in the package check phase.
  checkPhase = ''
    runHook preCheck
    go test ./...
    runHook postCheck
  '';

  ldflags = [
    "-s"
    "-w"
  ];

  meta = {
    description = "Local MCP bridge for an OpenCentauri printer";
    mainProgram = "carbonctl";
    license = lib.licenses.mit;
    platforms = lib.platforms.linux;
  };
}
