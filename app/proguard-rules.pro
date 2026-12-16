-dontwarn com.itos.coui.**
-dontwarn okhttp3.**
-dontwarn okio.**
-keepattributes *Annotation*, InnerClasses
-dontnote kotlinx.serialization.AnnotationsKt
-keepclassmembers class kotlinx.serialization.json.** {
    *** Companion;
}
-keepclasseswithmembers class kotlinx.serialization.json.** {
    kotlinx.serialization.KSerializer serializer(...);
}
-keep,includedescriptorclasses class dev.cobackup.data.**$$serializer { *; }
-keepclassmembers class dev.cobackup.data.** {
    *** Companion;
}
-keepclasseswithmembers class dev.cobackup.data.** {
    kotlinx.serialization.KSerializer serializer(...);
}
