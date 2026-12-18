#requires -Version 7.0
using namespace System.Security.Cryptography
# The signing key is a non-exportable, per-user Windows CNG key. The verifier
# is a public key blob. Public builds only need the latter.
function Initialize-YQReleaseKey {
    param([Parameter(Mandatory)][string]$Name)
    $public = Join-Path $PSScriptRoot 'verification-key.bin'
    $provider = [CngProvider]::MicrosoftSoftwareKeyStorageProvider
    if ([CngKey]::Exists($Name, $provider)) {
        $key = [CngKey]::Open($Name, $provider)
    } else {
        if (Test-Path -LiteralPath $public) { throw 'The original signing user is required. Key rotation must be a separate release.' }
        $settings = [CngKeyCreationParameters]::new()
        $settings.Provider = $provider
        $settings.KeyUsage = [CngKeyUsages]::Signing
        $settings.ExportPolicy = [CngExportPolicies]::None
        $settings.Parameters.Add([CngProperty]::new('Length',[BitConverter]::GetBytes([int]3072),[CngPropertyOptions]::None))
        $key = [CngKey]::Create([CngAlgorithm]::Rsa, $Name, $settings)
    }
    try {
        $blob = $key.Export([CngKeyBlobFormat]::GenericPublicBlob)
        if (Test-Path -LiteralPath $public) {
            if (![System.Linq.Enumerable]::SequenceEqual[byte]([IO.File]::ReadAllBytes($public), $blob)) {
                throw 'The update verification key and Windows signing key do not match.'
            }
        } else {
            [IO.File]::WriteAllBytes($public, $blob)
        }
    } finally { $key.Dispose() }
}

function Write-YQBuildInfo {
    param([hashtable]$Product,[string]$Target)
    if ($Product.Version -notmatch '^\d{1,4}\.\d{1,4}\.\d{1,4}$' -or
        $Product.Repository -notmatch '^[a-zA-Z0-9-]+/[a-zA-Z0-9-]+$' -or
        $Product.ProductId -notmatch '^[a-zA-Z0-9.]+$' -or $Product.AppId -notmatch '^[a-zA-Z0-9]+$') { throw 'Invalid product configuration' }
    $public = Join-Path $PSScriptRoot 'verification-key.bin'
    $blob = [Convert]::ToBase64String([IO.File]::ReadAllBytes($public))
    $info = @"
using System.Reflection;
[assembly: AssemblyVersion("$($Product.Version).0")]
[assembly: AssemblyFileVersion("$($Product.Version).0")]
[assembly: AssemblyInformationalVersion("$($Product.Version)")]
[assembly: AssemblyCompany("YQ")]
namespace YQDesktop
{
    internal static class BuildInfo
    {
        internal const string Version = "$($Product.Version)";
        internal const string Repository = "$($Product.Repository)";
        internal const string ProductId = "$($Product.ProductId)";
        internal const string AppId = "$($Product.AppId)";
        internal const string Verifier = "$blob";
    }
}
"@
    [IO.File]::WriteAllText($Target,$info)
}

function Write-YQUpdateManifest {
    param([hashtable]$Product,[string]$Setup,[string]$Output)
    $file = Get-Item -LiteralPath $Setup
    if ($file.Name -cne "YQVideoDownloader-Setup-$($Product.Version)-x64.exe") { throw 'Installer filename is not versioned correctly' }
    $description = [ordered]@{
        schema = 1
        product = $Product.ProductId
        repository = $Product.Repository
        version = $Product.Version
        size = $file.Length
        sha256 = (Get-FileHash -LiteralPath $Setup -Algorithm SHA256).Hash.ToLowerInvariant()
        notes = $Product.Notes -join [char]10
    }
    $body = [Text.Encoding]::UTF8.GetBytes(($description | ConvertTo-Json -Compress))
    $key = [CngKey]::Open($Product.SigningKeyName,[CngProvider]::MicrosoftSoftwareKeyStorageProvider)
    $rsa = [RSACng]::new($key)
    try {
        $sig = $rsa.SignData($body,[HashAlgorithmName]::SHA256,[RSASignaturePadding]::Pkcs1)
        $public = [IO.File]::ReadAllBytes((Join-Path $PSScriptRoot 'verification-key.bin'))
        if (![System.Linq.Enumerable]::SequenceEqual[byte]($public,$key.Export([CngKeyBlobFormat]::GenericPublicBlob))) {
            throw 'Refusing to sign with an unrecognized local key'
        }
    } finally { $rsa.Dispose(); $key.Dispose() }
    $envelope = [ordered]@{ payload=[Convert]::ToBase64String($body); signature=[Convert]::ToBase64String($sig) }
    [IO.File]::WriteAllText($Output,($envelope | ConvertTo-Json -Compress))
}
