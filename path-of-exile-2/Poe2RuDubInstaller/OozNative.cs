using System;
using System.Runtime.InteropServices;

namespace Poe2RuDubInstaller;

/// <summary>
/// P/Invoke wrapper for open-source C++ ooz.dll (Kraken / Mermaid / Selkie / Leviathan / raw 0xCC 0x06)
/// compiled statically with MSVC /O2 /MT and embedded into the single-file .exe.
/// </summary>
internal static class OozNative
{
    public const int SafeSpace = 64;

    [DllImport("ooz.dll", CallingConvention = CallingConvention.Cdecl, ExactSpelling = true)]
    private static extern int Kraken_Decompress(byte[] src, nuint srcLen, byte[] dst, nuint dstLen);

    public static byte[] DecompressChunk(byte[] src, int rawSize)
    {
        if (src.Length >= 2 && src[0] == 0xCC && src[1] == 0x06 && src.Length == rawSize + 2)
        {
            // Fast path for raw uncompressed Oodle frame (0xCC 0x06 + raw bytes)
            var direct = new byte[rawSize];
            Buffer.BlockCopy(src, 2, direct, 0, rawSize);
            return direct;
        }

        // Native ooz Kraken_Decompress mutates src buffer in-place for some Leviathan frames:
        // always pass a defensive copy so caller's compressed chunk cache stays pristine.
        var srcCopy = new byte[src.Length];
        Buffer.BlockCopy(src, 0, srcCopy, 0, src.Length);
        var dst = new byte[rawSize + SafeSpace];
        int res = Kraken_Decompress(srcCopy, (nuint)srcCopy.Length, dst, (nuint)rawSize);
        if (res != rawSize)
        {
            throw new InvalidOperationException($"Ooz Kraken_Decompress failed: expected {rawSize} bytes, got {res}.");
        }
        var trimmed = new byte[rawSize];
        Buffer.BlockCopy(dst, 0, trimmed, 0, rawSize);
        return trimmed;
    }

    public static byte[] PackRawChunk(ReadOnlySpan<byte> raw)
    {
        var packed = new byte[raw.Length + 2];
        packed[0] = 0xCC;
        packed[1] = 0x06;
        raw.CopyTo(packed.AsSpan(2));
        return packed;
    }
}
