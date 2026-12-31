"""Check the two signed bundles in the FT351 probe IPA."""
import pathlib, plistlib, subprocess, sys

app = pathlib.Path(sys.argv[1])
extension = app / 'PlugIns/MorphShareProbe.appex'
group = 'group.com.mistermorph.console'
group_key = 'com.apple.security.application-groups'
versions = []
teams = set()
for path, suffix, source in [(app, '', sys.argv[2]), (extension, '.share', sys.argv[3])]:
    info = plistlib.loads((path / 'Info.plist').read_bytes())
    bundle_id = 'com.mistermorph.console' + suffix
    assert info['CFBundleIdentifier'] == bundle_id, bundle_id
    versions.append((info['CFBundleShortVersionString'], info['CFBundleVersion']))
    embedded = path / 'embedded.mobileprovision'
    assert embedded.read_bytes() == pathlib.Path(source).read_bytes(), 'wrong profile for ' + bundle_id
    profile = plistlib.loads(subprocess.check_output(['security', 'cms', '-D', '-i', embedded]))
    signed = plistlib.loads(subprocess.check_output(['codesign', '-d', '--entitlements', '-', '--xml', path]))
    team = profile['TeamIdentifier'][0]
    teams.add(team)
    for ent in [profile['Entitlements'], signed]:
        assert ent['com.apple.developer.team-identifier'] == team, bundle_id
        assert ent['application-identifier'] == profile['ApplicationIdentifierPrefix'][0] + '.' + bundle_id, bundle_id
        assert group in ent[group_key], 'missing group for ' + bundle_id
    print('Verified profile, signature and App Group:', bundle_id, group, versions[-1])
assert len(teams) == 1 and versions[0] == versions[1], 'team or version mismatch'
ext = info['NSExtension']
assert ext['NSExtensionPointIdentifier'] == 'com.apple.share-services'
rule = ext['NSExtensionAttributes']['NSExtensionActivationRule']
assert rule['NSExtensionActivationSupportsWebURLWithMaxCount'] == 1 and rule['NSExtensionActivationSupportsText']
