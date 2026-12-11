package com.github.coollabsio.jean.mobile.androidweb

import android.view.View
import android.view.ViewGroup
import android.webkit.WebSettings
import android.webkit.WebView

fun makeWebPolicy(): WebPolicy = AndroidWebPolicy()

private class AndroidWebPolicy : WebPolicy {
    override fun allowHTTP(win: View) {
        val web = find(win) ?: throw IllegalStateException("the window shows no web view")
        web.settings.mixedContentMode = WebSettings.MIXED_CONTENT_ALWAYS_ALLOW
    }

    private fun find(v: View): WebView? {
        if (v is WebView) return v
        if (v is ViewGroup) for (i in 0 until v.childCount) find(v.getChildAt(i))?.let { return it }
        return null
    }
}
