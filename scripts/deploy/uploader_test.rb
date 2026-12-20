# frozen_string_literal: true

# Runs offline: every test publishes into a temp dir through the local route
# (CLAUDIO_PUBLISH_DIR) with the public-URL check off, so nothing reaches the
# macmini, the LAN or files.chiq.me.

require "minitest/autorun"
require "fileutils"
require "tmpdir"
require_relative "uploader"

class UploaderTest < Minitest::Test
  P = Uploader::ENV_PREFIX
  KEYS = %w[UPLOAD_BASE PUBLISH_DIR PUBLISH_ROUTE PUBLISH_VERIFY].map { |k| "#{P}_#{k}" }.freeze

  def setup
    @saved = KEYS.map { |k| [k, ENV[k]] }
    @dir = Dir.mktmpdir
    @publish = File.join(@dir, "files")
    Dir.mkdir(@publish)
    @source = File.join(@dir, "App-1.0.0.ipa")
    File.write(@source, "ipa bytes")
    File.chmod(0o600, @source)
    ENV["#{P}_UPLOAD_BASE"] = "https://files.example.com/"
    ENV["#{P}_PUBLISH_DIR"] = @publish
    ENV["#{P}_PUBLISH_VERIFY"] = "0"
    ENV.delete("#{P}_PUBLISH_ROUTE")
    Uploader.reset!
  end

  def teardown
    @saved.each { |k, v| v.nil? ? ENV.delete(k) : ENV[k] = v }
    FileUtils.remove_entry(@dir)
    Uploader.reset!
  end

  # Repos differ in how IpaBuilder.die stops (exit or raise); accept either.
  def assert_dies(pattern)
    message = nil
    _, err = capture_io do
      message = assert_raises(SystemExit, RuntimeError) { yield }.message
    end
    assert_match pattern, "#{err}#{message}"
  end

  def test_base_url_strips_the_trailing_slash_and_defaults_to_files_chiq_me
    assert_equal "https://files.example.com", Uploader.base_url
    ENV.delete("#{P}_UPLOAD_BASE")
    assert_equal "https://files.chiq.me", Uploader.base_url
  end

  def test_a_publish_dir_picks_the_local_route
    assert_equal :local, Uploader.route
    assert_match(/local copy/, Uploader.check!)
  end

  def test_upload_publishes_world_readable_under_the_pinned_name
    url = Uploader.upload(@source, name: "App-1.0.0.ipa")
    target = File.join(@publish, "App-1.0.0.ipa")
    assert_equal "https://files.example.com/files/App-1.0.0.ipa", url
    assert_equal "ipa bytes", File.read(target)
    assert_equal 0o644, File.stat(target).mode & 0o777
  end

  def test_upload_replaces_the_target_and_leaves_no_staging_file
    File.write(File.join(@publish, "app-manifest.plist"), "old")
    File.write(@source, "new")
    Uploader.upload(@source, name: "app-manifest.plist")
    assert_equal "new", File.read(File.join(@publish, "app-manifest.plist"))
    assert_equal ["app-manifest.plist"], Dir.children(@publish)
  end

  def test_upload_rejects_names_with_a_path
    assert_dies(/unsafe publish name/) { Uploader.upload(@source, name: "../escape.ipa") }
    refute File.exist?(File.join(@dir, "escape.ipa"))
  end

  def test_upload_rejects_a_missing_source
    assert_dies(/not found/) { Uploader.upload(File.join(@dir, "absent.ipa"), name: "x.ipa") }
  end

  def test_check_requires_an_https_base
    ENV["#{P}_UPLOAD_BASE"] = "http://files.example.com"
    assert_dies(%r{https://}) { Uploader.check! }
  end

  def test_check_dies_on_a_missing_publish_dir
    ENV["#{P}_PUBLISH_DIR"] = File.join(@dir, "nope")
    assert_dies(/not found/) { Uploader.check! }
  end

  def test_check_dies_on_a_read_only_publish_dir
    skip "root can write anywhere" if Process.uid.zero?
    File.chmod(0o500, @publish)
    assert_dies(/not writable/) { Uploader.check! }
  ensure
    File.chmod(0o700, @publish)
  end

  def test_an_unknown_forced_route_dies
    ENV["#{P}_PUBLISH_ROUTE"] = "ftp"
    assert_dies(/local, scp or api/) { Uploader.route }
  end

  def test_a_forced_route_wins_over_the_publish_dir
    ENV["#{P}_PUBLISH_ROUTE"] = "api"
    assert_equal :api, Uploader.route
  end
end
