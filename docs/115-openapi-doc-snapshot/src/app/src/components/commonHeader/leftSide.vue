//
//
//
//

	import Vuex from "vuex";

    export default {
		name: "leftSide",
        computed: {
            ...Vuex.mapState(['openPlatformStatus', 'isNeedCert']),
        },
        methods: {
            bindFunc () {
                top.window.OPEN_PLATFORM_LEFT_MENU = () => {
                    // 注册左侧栏，不注册的话commonheader会用默认的
                    let defaultNav = [
                        {
                            cls: "developer",
                            name: "开放平台",
                            key: "open",
                            title: "",
                            url: "//open.115.com",
                        },
                        {
                            cls: "developer-doc",
                            name: "开放文档",
                            key: "developer-doc",
                            title: "",
                            url: "/developer-doc",
                        },
                    ];
                    console.log(this.openPlatformStatus)
                    if (this.openPlatformStatus.loaded && (this.isNeedCert || this.openPlatformStatus.status == 1)) { //  && this.openPlatformStatus.status == 1
                        defaultNav = [
                            ...defaultNav,
                            {
                                cls: "developer-manage",
                                name: "应用管理",
                                key: "apps",
                                title: "",
                                url: "//open.115.com/apps",
                            },
                        ]
                    }
                    return defaultNav;
                }
            }
        },
		mounted() {
            this.bindFunc();
			window.CommonHeader.writeLeftNav('open', false, '#js_main_left_sider');
		},
        watch: {
            openPlatformStatus: {
                deep: true,
                handler: function() {
                    $('#js_main_left_sider').empty();
                    window.CommonHeader.writeLeftNav('open', false, '#js_main_left_sider');
                }
            }
        }
	}
