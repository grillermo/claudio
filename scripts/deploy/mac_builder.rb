# frozen_string_literal: true

# mac_builder.rb
#
# Builds Claudio for Mac for ../../deploy-mac: bumps the ClaudioMac target in ios/project.yml,
# runs xcodegen, archives the ClaudioMac scheme signed with the team's Apple Development
# certificate (hardened runtime, not notarized), zips the .app with ditto and writes the JSON
# manifest the app's update banner reads (ClaudioCore's MacUpdateManifest).
#
# A Development-signed, un-notarized app runs on any Mac as long as it arrives without the
# quarantine flag: curl (scripts/install-mac) and the in-app updater (URLSession) don't set it.
# A zip downloaded in a browser does, and Gatekeeper then refuses to open it.
#
# Plain Ruby 2.6 (the macmini's system Ruby): no endless defs, no pattern matching.

require "digest"
require "fileutils"
require "json"
require "shellwords"

require_relative "ipa_builder"
require_relative "release"

module MacBuilder
  module_function

  TARGET = "ClaudioMac"
  SCHEME = "ClaudioMac"
  APP_NAME = IpaBuilder::APP_NAME
  # The pinned name the app's ClaudioMacManifestURL points at.
  MANIFEST_NAME = "claudio-mac-manifest.json"
  TAG_PREFIX = "claudio-mac-v"

  # Versioned, like the .ipa: Cloudflare's edge caches zips for hours and ignores
  # Cache-Control, so a pinned name would serve the previous release and fail the hash check.
  def zip_name(version)
    "#{APP_NAME}-mac-#{version}.zip"
  end

  def manifest_json(version:, build:, url:, zip_bytes:, notes:)
    JSON.pretty_generate("version" => version, "build" => build, "url" => url,
                         "sha256" => Digest::SHA256.hexdigest(zip_bytes), "notes" => notes)
  end

  # Sets MARKETING_VERSION and bumps CURRENT_PROJECT_VERSION inside the ClaudioMac target only.
  def bump_versions(yml, version)
    _, build = Release.target_versions(yml, TARGET)
    Release.set_target_versions(yml, TARGET, version: version, build: (build.to_i + 1).to_s)
  end

  # Archives ClaudioMac into `out_dir` and zips the app there. Returns [app, zip].
  # `manifest_url` goes in as a command-line build setting (an xcconfig reads the `//` in a
  # URL as a comment), which Info.plist expands into ClaudioMacManifestURL.
  def build(manifest_url:, out_dir:, zip_name:)
    b = IpaBuilder
    ios = File.join(b::REPO_ROOT, "ios")

    b.step "Generating Xcode project (xcodegen)"
    b.run("#{Shellwords.escape(b.resolve_xcodegen)} -q", chdir: ios)

    ENV["DEVELOPER_DIR"] = b.resolve_developer_dir
    puts "    DEVELOPER_DIR=#{ENV['DEVELOPER_DIR']}"

    archive = File.join(out_dir, "#{APP_NAME}-mac.xcarchive")
    signing = b.unsigned? ? "CODE_SIGNING_ALLOWED=NO " : "DEVELOPMENT_TEAM=#{Shellwords.escape(b.team_id)} "

    b.step "Archiving #{SCHEME} (xcodebuild)#{b.unsigned? ? ' [UNSIGNED]' : ''}"
    b.run(
      "xcodebuild " \
      "-project Claudio.xcodeproj " \
      "-scheme #{SCHEME} " \
      "-configuration Release " \
      "-destination 'generic/platform=macOS' " \
      "-archivePath #{Shellwords.escape(archive)} " \
      "#{signing}" \
      "CLAUDIO_MAC_MANIFEST_URL=#{Shellwords.escape(manifest_url)} " \
      "-allowProvisioningUpdates " \
      "archive",
      chdir: ios
    )

    app = File.join(archive, "Products", "Applications", "#{APP_NAME}.app")
    b.die("no #{APP_NAME}.app inside the archive: #{app}") unless Dir.exist?(app)
    b.run("codesign --verify --deep --strict #{Shellwords.escape(app)}", chdir: out_dir) unless b.unsigned?
    puts b.green("    Built: #{app}")

    b.step "Zipping (ditto)"
    zip = File.join(out_dir, zip_name)
    # ditto keeps the bundle's symlinks and extended attributes, which a plain zip can mangle
    # and the code signature depends on.
    b.run("/usr/bin/ditto -c -k --keepParent #{Shellwords.escape(app)} #{Shellwords.escape(zip)}", chdir: out_dir)
    [app, zip]
  end

  # Replaces /Applications/Claudio.app with `app` and opens it, quitting a running copy first.
  def install_locally(app, dest: "/Applications/#{APP_NAME}.app")
    b = IpaBuilder
    b.step "Installing into #{dest}"
    system("osascript", "-e", %(quit app "#{APP_NAME}"), err: File::NULL)
    # Give it a moment to exit; a copy that hangs on is killed rather than left half-replaced.
    20.times do
      break unless system("pgrep", "-xq", APP_NAME)

      sleep 0.25
    end
    system("pkill", "-x", APP_NAME) if system("pgrep", "-xq", APP_NAME)

    staged = "#{dest}.installing-#{Process.pid}"
    FileUtils.rm_rf(staged)
    b.run("/usr/bin/ditto #{Shellwords.escape(app)} #{Shellwords.escape(staged)}", chdir: File.dirname(dest))
    FileUtils.rm_rf(dest)
    File.rename(staged, dest)
    b.run("open #{Shellwords.escape(dest)}", chdir: File.dirname(dest))
  end
end
