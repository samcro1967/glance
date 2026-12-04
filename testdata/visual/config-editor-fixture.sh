prepare_config_editor_fixture() {
    local directory="$1"
    mkdir -m 700 "$directory/config" "$directory/recovery"
    cp -R testdata/config-editor/. "$directory/config/"
    node -e '
        const fs = require("node:fs");
        const root = process.argv[1];
        const file = root + "/glance.yml";
        const content = fs.readFileSync(file, "utf8").replace(
            "file-profile-root: /glance-fixture/approved-files",
            "file-profile-root: " + JSON.stringify(fs.realpathSync(root + "/approved-files"))
        );
        fs.writeFileSync(file, content);
    ' "$directory/config"
    # A checkout in a shared repository can make these inputs group-writable.
    # Qualify the disposable fixture with private modes on every source.
    find "$directory/config" -type d -exec chmod 0700 {} +
    find "$directory/config" -type f -exec chmod 0600 {} +
    openssl req -x509 -newkey rsa:2048 -noenc -days 1 -subj /CN=localhost \
        -addext subjectAltName=DNS:localhost -keyout "$directory/key.pem" -out "$directory/cert.pem" 2>/dev/null
}
