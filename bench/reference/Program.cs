// Times the workloads of the Go benchmark module with the published C# library,
// at the same parallelism, and writes one JSON array of {row, ns, bytes}.
//
//   dotnet run -c Release -- <inputs dir> <parallelism> <out.json>
using System.Diagnostics;
using System.Security.Cryptography.X509Certificates;
using System.Text.Json;
using OnePdf;
using OnePdf.Text;

string inputs = args.Length > 0 ? args[0] : "inputs";
int par = args.Length > 1 ? int.Parse(args[1]) : 4;
string outPath = args.Length > 2 ? args[2] : "csharp.json";

byte[] Read(string n) => File.ReadAllBytes(Path.Combine(inputs, n));
var results = new List<object>();

// Runs fn until at least 1 s and 5 iterations have passed, after two warm-ups, and records the median.
void Row(string row, Func<long> fn)
{
    long check = fn(); fn();
    var times = new List<double>();
    var total = Stopwatch.StartNew();
    long before = GC.GetAllocatedBytesForCurrentThread();
    while (times.Count < 5 || total.Elapsed.TotalSeconds < 1.0)
    {
        var sw = Stopwatch.StartNew();
        long c = fn();
        sw.Stop();
        if (c != check) throw new Exception($"{row}: result changed between runs ({c} vs {check})");
        times.Add(sw.Elapsed.TotalMilliseconds * 1e6);
        if (times.Count >= 200) break;
    }
    long bytes = (GC.GetAllocatedBytesForCurrentThread() - before) / (times.Count + 0L);
    times.Sort();
    double med = times[times.Count / 2];
    results.Add(new { row, ns = med, bytes, check });
    Console.WriteLine($"{row}\t{med / 1e6:F3} ms\tcheck={check}");
}

OnePdf.Fonts.FontsPackage.Register(); // the substitute fonts PDF/A needs for unembedded Helvetica

byte[] text300 = Read("text300.pdf");
var opts = (int degree) => new PdfTextOptions { MaxDegreeOfParallelism = degree };

Row("Words/text300", () =>
{
    using var doc = PdfDocument.Open(text300);
    long n = 0;
    foreach (var p in doc.ExtractText(opts(1))) foreach (var w in p.Words) n++;
    return n;
});

Row("TextParallel/text300", () =>
{
    using var doc = PdfDocument.Open(text300);
    long n = 0;
    foreach (var p in doc.ExtractText(opts(par))) n += p.Text.Length;
    return n;
});

Row("Text/text300", () =>
{
    using var doc = PdfDocument.Open(text300);
    long n = 0;
    foreach (var p in doc.ExtractText(opts(1))) n += p.Text.Length;
    return n;
});

foreach (var name in new[] { "vector", "textpage" })
{
    byte[] data = Read(name + ".pdf");
    using var doc = PdfDocument.Open(data);
    Row($"Interpret/{name}", () =>
    {
        var list = new PdfDisplayList();
        doc.Pages[0].Interpret(list);
        return list.ItemCount;
    });
}

byte[] small = Read("small.pdf");
Row("Open/small", () => { using var d = PdfDocument.Open(small); return d.PageCount; });
byte[] p1000 = Read("pages1000.pdf");
Row("Open/pages1000", () => { using var d = PdfDocument.Open(p1000); return d.PageCount; });

// Metadata: page count, Info title and author, XMP title; the check value is
// only returned when the title and author are the generator's.
byte[] meta = Read("metadata.pdf");
Row("Metadata/text300", () =>
{
    using var d = PdfDocument.Open(meta);
    string title = d.Info.Title ?? "", author = d.Info.Author ?? "", xmp = d.Xmp?.Title ?? "";
    if (title != "Benchmark Report 2026" || author != "Ada Lovelace" || xmp != title) throw new Exception("metadata differs");
    return d.PageCount;
});

Row("ConvertPDFA/small", () =>
{
    using var src = new MemoryStream(small);
    using var dst = new MemoryStream();
    PdfAConverter.Convert(src, dst, new PdfAConversionOptions());
    return dst.Length > 0 ? 1 : 0;
});

// Verify: the Go side signs text300 and writes signed.pdf and signer.der.
if (File.Exists(Path.Combine(inputs, "signed.pdf")))
{
    byte[] signed = Read("signed.pdf");
    var cert = X509CertificateLoader.LoadCertificate(Read("signer.der"));
    Row("Verify/text300", () =>
    {
        using var d = PdfDocument.Open(signed);
        var rep = d.VerifySignatures(new PdfSignatureVerifyOptions { TrustAnchors = [cert] });
        if (!rep.AllValid) Console.Error.WriteLine("verify: " + rep.Summary + " " + string.Join(";", rep.Signatures.Select(v => $"int={v.Integrity} sig={v.SignatureCheck} chain={v.Chain} ku={v.KeyUsage} br={v.ByteRange} cov={v.Coverage}")));
        return rep.AllValid ? 1 : 0;
    });
}

File.WriteAllText(outPath, JsonSerializer.Serialize(results));
